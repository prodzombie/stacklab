package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// CLI runs Stacklab commands from a directory containing stacklab.yaml.
type CLI struct {
	Directory string
	Stdout    io.Writer
}

// Run executes one command and writes the result in text or JSON.
func (cli CLI) Run(ctx context.Context, args ...string) (commandErr error) {
	if cli.Stdout == nil {
		cli.Stdout = io.Discard
	}
	dir, err := filepath.Abs(cli.Directory)
	if err != nil {
		return err
	}
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--json" })
	wroteJSON := false
	defer func() {
		if commandErr != nil && asJSON && !wroteJSON {
			writeErr := json.NewEncoder(cli.Stdout).Encode(map[string]string{"error": commandErr.Error()})
			if writeErr != nil {
				commandErr = errors.Join(commandErr, writeErr)
			}
		}
	}()
	result := func(value any, message string) error {
		if asJSON {
			wroteJSON = true
			return json.NewEncoder(cli.Stdout).Encode(value)
		}
		_, err := fmt.Fprintln(cli.Stdout, message)
		return err
	}
	switch {
	case len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "help" || args[0] == "-h"):
		return result(map[string]any{"commands": commands}, usage())
	case len(args) == 2 && args[0] == "snapshot":
		snapshot, err := takeSnapshot(ctx, dir, args[1])
		if err != nil {
			return err
		}
		return result(snapshot, "Saved snapshot "+snapshot.Name)
	case len(args) >= 2 && (args[0] == "logs" || args[0] == "discover"), len(args) >= 3 && args[0] == "metrics":
		g, err := experimentGrafana(dir, args[1])
		if err != nil {
			return err
		}
		var data interface{ text() string }
		switch args[0] {
		case "discover":
			data, err = g.discover(ctx, args[2:])
		case "logs":
			data, err = g.logs(ctx, args[2:])
		case "metrics":
			data, err = g.metrics(ctx, args[2], args[3:])
		}
		if err != nil {
			return err
		}
		if asJSON {
			return result(data, "")
		}
		return result(data, data.text())
	case len(args) == 4 && args[0] == "create" && args[2] == "--from":
		e, err := create(ctx, dir, args[1], args[3])
		if err != nil {
			return err
		}
		return result(e, e.Directory)
	case len(args) == 2 && (args[0] == "up" || args[0] == "down"), len(args) == 3 && args[0] == "build":
		e, unlock, err := openLocked(ctx, dir, args[1])
		if err != nil {
			return err
		}
		defer unlock()
		if args[0] != "down" {
			if e.waitTimeout, err = waitTimeout(dir); err != nil {
				return err
			}
		}
		if args[0] == "down" {
			if err := e.down(ctx); err != nil {
				return err
			}
			return result(Status{Name: e.Name, Project: e.Project, Directory: e.Directory, Shared: e.Shared, Services: []Service{}}, "Stopped "+e.Name)
		}
		if args[0] == "build" {
			err = e.build(ctx, args[2])
		} else if e.Replay {
			err = e.startImages(ctx)
		} else {
			err = e.startWorkspaces(ctx, dir)
		}
		if err != nil {
			return err
		}
		status, err := e.status(ctx)
		if err != nil {
			return err
		}
		return result(status, status.text())
	case len(args) == 4 && args[0] == "run" && args[2] == "--scenario":
		e, unlock, err := openLocked(ctx, dir, args[1])
		if err != nil {
			return err
		}
		defer unlock()
		s, ok := e.Scenarios[args[3]]
		if !ok {
			return fmt.Errorf("unknown scenario %q", args[3])
		}
		m := e.execute(ctx, s)
		if err := replaceJSON(filepath.Join(e.Directory, "run.json"), savedRun{Scenario: args[3], Result: m}); err != nil {
			return err
		}
		if err := result(m, m.text()); err != nil {
			return err
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		return nil
	case len(args) == 5 && args[0] == "compare" && args[3] == "--scenario":
		report, err := compare(ctx, dir, args[1], args[2], args[4])
		if err != nil {
			return err
		}
		return result(report, report.text())
	case (len(args) == 2 || len(args) == 4 && args[2] == "--name") && args[0] == "replay":
		var name string
		if len(args) == 4 {
			name = args[3]
		}
		status, err := replay(ctx, dir, args[1], name)
		if err != nil {
			return err
		}
		return result(status, status.text())
	case len(args) == 4 && args[0] == "export" && args[2] == "-o":
		e, unlock, err := openLocked(ctx, dir, args[1])
		if err != nil {
			return err
		}
		defer unlock()
		target := args[3]
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		info, err := e.export(ctx, target)
		if err != nil {
			return err
		}
		return result(info, info.text())
	case len(args) == 1 && args[0] == "status":
		items, err := allStatus(ctx, dir)
		if err != nil {
			return err
		}
		lines := []string{}
		for _, s := range items {
			lines = append(lines, s.text())
		}
		return result(items, strings.Join(lines, "\n"))
	default:
		return errors.New(usage())
	}
}

func run(ctx context.Context, dir, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", program, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

var commands = []string{
	"snapshot NAME",
	"create NAME --from SNAPSHOT",
	"up NAME",
	"status",
	"discover NAME [--since DURATION]",
	"logs NAME [SERVICE] [--search TEXT] [--since DURATION] [--limit N]",
	"metrics NAME PROMQL [--since DURATION [--step DURATION]] [--limit N]",
	"build NAME SERVICE",
	"run NAME --scenario SCENARIO",
	"compare A B --scenario SCENARIO",
	"export NAME -o FILE.tar.gz",
	"replay FILE.tar.gz [--name NAME]",
	"down NAME",
}

func usage() string {
	return "Usage\n  stacklab " + strings.Join(commands, "\n  stacklab ") + `

Use --json with any command.
Run from the directory containing stacklab.yaml.
Replay accepts trusted archives in an empty directory.
Down removes containers, networks and volumes and keeps your workspaces.
Set wait_timeout in stacklab.yaml to allow slower starts (default 2m).
List host directories under shared in stacklab.yaml to mount them read-only.
A shared directory may lie inside a repository, but not contain one.
Experiments that mount them cannot run comparisons or export.

Discover lists services, metric names and labels seen in the last 15m.
Logs default to 100 matches in the last 15m (maximum 1000).
Metrics default to an instant query and 100 series (maximum 1000).
Use --since for a range with at most 1000 samples per series.
Stacklab adds the experiment matcher to each PromQL selector.
Set STACKLAB_GRAFANA_TOKEN to a read-only service account token.
Configure data sources in stacklab.yaml

observability:
  grafana_url: https://grafana.example.com
  loki_uid: my-loki
  prometheus_uid: my-prometheus-or-mimir

Use example/stacklab.alloy to label Docker targets with stacklab_experiment and stacklab_service.`
}
