package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Scenario runs a command in a fresh container using a service's image and network.
type Scenario struct {
	Service string        `yaml:"service" json:"service"`
	Command []string      `yaml:"command" json:"command"`
	Timeout time.Duration `yaml:"timeout" json:"timeout_ns"`
}

// Measurement records one command's wall time, exit status, output and optional numeric metrics.
type Measurement struct {
	Duration time.Duration      `json:"duration_ns"`
	ExitCode int                `json:"exit_code"`
	Output   string             `json:"output,omitempty"`
	Metrics  map[string]float64 `json:"metrics,omitempty"`
	Error    string             `json:"error,omitempty"`
}

func (m Measurement) text() string {
	return fmt.Sprintf("exit %d  %s\n%s", m.ExitCode, m.Duration, m.Output)
}

func (s Scenario) check() error {
	if s.Service == "" || strings.HasPrefix(s.Service, "-") || len(s.Command) == 0 || s.Command[0] == "" || s.Timeout <= 0 {
		return errors.New("need a service, a command and a positive timeout")
	}
	return nil
}

func (e Experiment) execute(ctx context.Context, s Scenario) Measurement {
	return measure(ctx, s, func(ctx context.Context) ([]byte, error) {
		args := []string{"run", "--rm", "--no-deps", "-T", "--name", e.Project + "-scenario", "--entrypoint", s.Command[0], s.Service}
		return e.compose(ctx, append(args, s.Command[1:]...)...)
	})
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
