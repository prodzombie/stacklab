package stacklab

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Experiment identifies the workspaces and Compose project that belong to one trial.
type Experiment struct {
	Required          []string            `json:"required_environment,omitempty"`
	Replay            bool                `json:"replay,omitempty"`
	PublicEnvironment []string            `json:"public_environment,omitempty"`
	Shared            []string            `json:"shared,omitempty"`
	Name              string              `json:"name"`
	Directory         string              `json:"directory"`
	Project           string              `json:"project"`
	Base              Snapshot            `json:"base"`
	Scenarios         map[string]Scenario `json:"scenarios,omitempty"`
	waitTimeout       time.Duration
}

func experimentAt(dir, name string) (Experiment, error) {
	if !validName.MatchString(name) {
		return Experiment{}, fmt.Errorf("invalid experiment name %q", name)
	}
	path := filepath.Join(dir, ".stacklab", "experiments", name)
	id := sha256.Sum256([]byte(path))
	return Experiment{Name: name, Directory: path, Project: fmt.Sprintf("sl-%s-%x", name, id[:6])}, nil
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func create(ctx context.Context, dir, name, from string) (Experiment, error) {
	e, err := experimentAt(dir, name)
	if err != nil {
		return e, err
	}
	if !validName.MatchString(from) {
		return e, fmt.Errorf("invalid snapshot name %q", from)
	}
	if err := readJSON(filepath.Join(dir, ".stacklab", "snapshots", from+".json"), &e.Base); err != nil {
		return e, err
	}
	c, err := readConfig(dir)
	if err != nil {
		return e, err
	}
	e.Scenarios = c.Scenarios
	e.PublicEnvironment = c.PublicEnvironment
	e.Shared = c.Shared
	if len(c.Repositories) != len(e.Base.Revisions) {
		return e, errors.New("snapshot and configuration list different repositories")
	}
	unlock, err := e.lock(ctx)
	if err != nil {
		return e, err
	}
	defer unlock()
	for repo, path := range c.Repositories {
		id := e.Base.Revisions[repo]
		if !commitID.MatchString(id) {
			return e, fmt.Errorf("expected a full commit ID for %s", repo)
		}
		found, err := run(ctx, path, "jj", "--ignore-working-copy", "log", "--no-graph", "-r", id, "-T", "commit_id")
		if err != nil {
			return e, fmt.Errorf("resolve %s revision: %w", repo, err)
		}
		if strings.TrimSpace(string(found)) != id {
			return e, fmt.Errorf("missing revision %s for %s", id, repo)
		}
	}
	if err := os.MkdirAll(filepath.Dir(e.Directory), 0700); err != nil {
		return e, err
	}
	if err := os.Mkdir(e.Directory, 0700); err != nil {
		return e, err
	}
	added := map[string]string{}
	for repo, path := range c.Repositories {
		_, err = run(ctx, path, "jj", "workspace", "add", "--name", e.Project+"-"+repo, "-r", e.Base.Revisions[repo], filepath.Join(e.Directory, repo))
		if err != nil {
			break
		}
		added[repo] = path
	}
	if err == nil {
		err = saveNew(filepath.Join(e.Directory, "experiment.json"), e)
	}
	if err != nil {
		for repo, path := range added {
			_, failed := run(context.WithoutCancel(ctx), path, "jj", "workspace", "forget", e.Project+"-"+repo)
			err = errors.Join(err, failed)
		}
		err = errors.Join(err, os.RemoveAll(e.Directory))
	}
	return e, err
}

func loadExperiment(dir, name string) (Experiment, error) {
	e, err := experimentAt(dir, name)
	if err != nil {
		return e, err
	}
	var stored Experiment
	if err := readJSON(filepath.Join(e.Directory, "experiment.json"), &stored); err != nil {
		return e, err
	}
	if e.Project != stored.Project || e.Directory != stored.Directory || e.Name != stored.Name {
		return e, fmt.Errorf("experiment %q no longer matches its directory", name)
	}
	return stored, nil
}
