package stacklab

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BuildSource identifies the workspace commit used to build a single service.
type BuildSource struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}

func (e Experiment) buildSources(ctx context.Context, only string) (map[string]BuildSource, error) {
	var model composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
		return nil, err
	}
	if only != "" && model.Services[only]["build"] == nil {
		return nil, fmt.Errorf("service %q has no build context in %s", only, e.Name)
	}
	sources := map[string]BuildSource{}
	for name, s := range model.Services {
		build, ok := s["build"].(object)
		if !ok || (only != "" && name != only) {
			continue
		}
		path, _ := build["context"].(string)
		relative, err := filepath.Rel(e.Directory, path)
		repo, _, _ := strings.Cut(relative, string(filepath.Separator))
		if err != nil || e.Base.Revisions[repo] == "" {
			return nil, fmt.Errorf("no workspace for %s", name)
		}
		commit, err := workspaceCommit(ctx, filepath.Join(e.Directory, repo))
		if err != nil {
			return nil, err
		}
		sources[name] = BuildSource{Repository: repo, Commit: commit}
	}
	return sources, nil
}

func workspaceCommit(ctx context.Context, path string) (string, error) {
	rev, err := run(ctx, path, "jj", "log", "-r", "@", "--no-graph", "-T", "commit_id")
	return strings.TrimSpace(string(rev)), err
}

func (e Experiment) recordBuild(ctx context.Context, sources map[string]BuildSource) error {
	path := filepath.Join(e.Directory, "builds.json")
	saved := map[string]BuildSource{}
	if err := readJSON(path, &saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for name, src := range sources {
		current, err := workspaceCommit(ctx, filepath.Join(e.Directory, src.Repository))
		if err != nil {
			return err
		}
		if current != src.Commit {
			return fmt.Errorf("workspace %s changed during the build, rebuild %s", src.Repository, name)
		}
		saved[name] = src
	}
	return replaceJSON(path, saved)
}

func (e Experiment) build(ctx context.Context, only string) error {
	sources, err := e.buildSources(ctx, only)
	if err != nil {
		return err
	}
	if only == "" {
		_, err = e.compose(ctx, "up", "--build", "--wait", "--wait-timeout", "120")
	} else {
		if _, err = e.compose(ctx, "build", only); err == nil {
			_, err = e.compose(ctx, "up", "--no-deps", "--no-build", "--force-recreate", "--wait", "--wait-timeout", "120", only)
		}
	}
	if err != nil {
		return err
	}
	return e.recordBuild(ctx, sources)
}
