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

	"go.yaml.in/yaml/v3"
)

// CLI runs Stacklab commands from a directory containing stacklab.yaml.
type CLI struct {
	Directory string
	Stdout    io.Writer
}

// Run executes one command and writes the result in text or JSON.
func (cli CLI) Run(ctx context.Context, args ...string) error {
	dir, err := filepath.Abs(cli.Directory)
	if err != nil {
		return err
	}
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--json" })
	if len(args) != 2 || args[0] != "snapshot" {
		return errors.New("usage: stacklab snapshot NAME [--json]")
	}
	snapshot, err := takeSnapshot(ctx, dir, args[1])
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(cli.Stdout).Encode(snapshot)
	}
	_, err = fmt.Fprintln(cli.Stdout, "Saved snapshot", snapshot.Name)
	return err
}

type config struct {
	Repositories map[string]string `yaml:"repositories"`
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
	return c, nil
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func run(ctx context.Context, dir, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", program, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
