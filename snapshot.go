package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot records the exact commits selected from a group of repositories.
type Snapshot struct {
	Name      string            `json:"name"`
	Revisions map[string]string `json:"revisions"`
}

func takeSnapshot(ctx context.Context, dir, name string) (Snapshot, error) {
	s := Snapshot{Name: name, Revisions: make(map[string]string)}
	if !validName.MatchString(name) {
		return s, fmt.Errorf("invalid snapshot name %q", name)
	}
	c, err := readConfig(dir)
	if err != nil {
		return s, err
	}
	for repo, path := range c.Repositories {
		rev, err := run(ctx, path, "jj", "log", "-r", "@", "--no-graph", "-T", "commit_id")
		if err != nil {
			return s, fmt.Errorf("snapshot %s: %w", repo, err)
		}
		s.Revisions[repo] = strings.TrimSpace(string(rev))
	}
	if err := initState(dir); err != nil {
		return s, err
	}
	return s, saveNew(filepath.Join(dir, ".stacklab", "snapshots", name+".json"), s)
}

func saveNew(path string, value any) error { return writeJSON(path, value, os.Link) }

func replaceJSON(path string, value any) error { return writeJSON(path, value, os.Rename) }

func writeJSON(path string, value any, commit func(string, string) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(value); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return commit(file.Name(), path)
}

func initState(dir string) error {
	state := filepath.Join(dir, ".stacklab")
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(state, ".gitignore"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	return errors.Join(err, f.Close())
}
