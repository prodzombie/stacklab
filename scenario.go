package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Scenario runs a command in a fresh container by default.
// InPlace uses the running service and its timeout utility to bound the command.
type Scenario struct {
	InPlace bool          `yaml:"in_place" json:"in_place,omitempty"`
	Service string        `yaml:"service" json:"service"`
	Command []string      `yaml:"command" json:"command"`
	Timeout time.Duration `yaml:"timeout" json:"timeout_ns"`
}

// Measurement records one command's wall time, exit status, output and optional numeric metrics.
type Measurement struct {
	Resources []ResourceSample   `json:"resources,omitempty"`
	Duration  time.Duration      `json:"duration_ns"`
	ExitCode  int                `json:"exit_code"`
	Output    string             `json:"output,omitempty"`
	Metrics   map[string]float64 `json:"metrics,omitempty"`
	Error     string             `json:"error,omitempty"`
}

func (m Measurement) text() string {
	return fmt.Sprintf("exit %d  %s\n%s", m.ExitCode, m.Duration, m.Output)
}

func (s Scenario) check() error {
	if s.InPlace && (s.Timeout < time.Second || s.Timeout%time.Second != 0) {
		return errors.New("in_place requires a timeout in whole seconds")
	}
	if s.Service == "" || strings.HasPrefix(s.Service, "-") || len(s.Command) == 0 || s.Command[0] == "" || s.Timeout <= 0 {
		return errors.New("need a service, a command and a positive timeout")
	}
	return nil
}

func (e Experiment) execute(ctx context.Context, s Scenario) Measurement {
	if s.InPlace {
		return measure(ctx, s, func(ctx context.Context) ([]byte, error) {
			args := []string{"exec", "-T", s.Service, "timeout", "-s", "KILL", strconv.FormatInt(int64(s.Timeout/time.Second), 10)}
			return e.compose(ctx, append(args, s.Command...)...)
		})
	}
	name := e.Project + "-scenario"
	m := measure(ctx, s, func(ctx context.Context) ([]byte, error) {
		args := []string{"run", "--rm", "--no-deps", "-T", "--name", name, "--entrypoint", s.Command[0], s.Service}
		return e.compose(ctx, append(args, s.Command[1:]...)...)
	})
	if m.ExitCode == -1 {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		id, err := run(cleanup, e.Directory, "docker", "container", "inspect", "--format", `{{.Id}} {{index .Config.Labels "com.docker.compose.project"}}`, name)
		fields := strings.Fields(string(id))
		if err == nil && len(fields) == 2 && fields[1] == e.Project {
			_, err = run(cleanup, e.Directory, "docker", "kill", fields[0])
			if err == nil {
				_, err = run(cleanup, e.Directory, "docker", "rm", "-f", fields[0])
			}
		}
		if err != nil && strings.Contains(err.Error(), "No such") {
			err = nil
		}
		if err != nil {
			m.Error += "; cleanup: " + err.Error()
		}
	}
	return m
}

func measure(ctx context.Context, s Scenario, execute func(context.Context) ([]byte, error)) Measurement {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	start := time.Now()
	out, err := execute(ctx)
	m := Measurement{Duration: time.Since(start), Output: strings.TrimSpace(string(out))}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		m.Error = err.Error()
		m.ExitCode = -1
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			m.ExitCode = exit.ExitCode()
		}
		return m
	}
	var metrics map[string]float64
	if json.Unmarshal(out, &metrics) == nil {
		m.Metrics = metrics
	}
	return m
}
