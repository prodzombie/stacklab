package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// CLI runs Stacklab commands from a directory containing stacklab.yaml.
type CLI struct {
	Directory string
	Stdout    io.Writer
}

// Run executes one command and writes the result in text or JSON.
func (cli CLI) Run(ctx context.Context, args ...string) error {
	if cli.Stdout == nil {
		cli.Stdout = io.Discard
	}
	dir, err := filepath.Abs(cli.Directory)
	if err != nil {
		return err
	}
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--json" })
	result := func(value any, message string) error {
		if asJSON {
			return json.NewEncoder(cli.Stdout).Encode(value)
		}
		_, err := fmt.Fprintln(cli.Stdout, message)
		return err
	}
	switch {
	case len(args) == 2 && args[0] == "snapshot":
		snapshot, err := takeSnapshot(ctx, dir, args[1])
		if err != nil {
			return err
		}
		return result(snapshot, "Saved snapshot "+snapshot.Name)
	case len(args) == 4 && args[0] == "create" && args[2] == "--from":
		e, err := create(ctx, dir, args[1], args[3])
		if err != nil {
			return err
		}
		return result(e, e.Directory)
	case len(args) == 2 && (args[0] == "up" || args[0] == "down"), len(args) == 3 && args[0] == "build":
		e, err := loadExperiment(dir, args[1])
		if err != nil {
			return err
		}
		unlock, err := e.lock(ctx)
		if err != nil {
			return err
		}
		defer unlock()
		if args[0] == "down" {
			if err := e.down(ctx); err != nil {
				return err
			}
			return result(Status{Name: e.Name, Project: e.Project, Directory: e.Directory, Services: []Service{}}, "Stopped "+e.Name)
		}
		if args[0] == "build" {
			err = e.build(ctx, args[2])
		} else if e.Replay {
			err = e.startImages(ctx)
		} else if err = e.prepare(ctx, dir); err == nil {
			err = e.build(ctx, "")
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
		e, err := loadExperiment(dir, args[1])
		if err != nil {
			return err
		}
		unlock, err := e.lock(ctx)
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
		e, err := loadExperiment(dir, args[1])
		if err != nil {
			return err
		}
		unlock, err := e.lock(ctx)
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
		return errors.New("usage: stacklab snapshot NAME | create NAME --from SNAPSHOT [--json]")
	}
}

type config struct {
	PublicEnvironment []string            `yaml:"public_environment"`
	Repositories      map[string]string   `yaml:"repositories"`
	Compose           string              `yaml:"compose"`
	Scenarios         map[string]Scenario `yaml:"scenarios"`
}

func readConfig(dir string) (config, error) {
	var c config
	f, err := os.Open(filepath.Join(dir, "stacklab.yaml"))
	if err != nil {
		return c, err
	}
	defer f.Close()
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil {
		return c, fmt.Errorf("stacklab.yaml: %w", err)
	}
	if len(c.Repositories) == 0 {
		return c, errors.New("stacklab.yaml: missing repositories")
	}
	if c.Compose == "" {
		c.Compose = "compose.yaml"
	}
	if !filepath.IsAbs(c.Compose) {
		c.Compose = filepath.Join(dir, c.Compose)
	}
	for repo, path := range c.Repositories {
		if !validName.MatchString(repo) || path == "" {
			return c, fmt.Errorf("invalid repository %q", repo)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		c.Repositories[repo] = filepath.Clean(path)
	}
	for name, s := range c.Scenarios {
		if err := s.check(); err != nil {
			return c, fmt.Errorf("scenario %s: %w", name, err)
		}
	}
	return c, nil
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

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
