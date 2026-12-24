package stacklab

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

func (e Experiment) recreate(ctx context.Context, only string) error {
	var model composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
		return err
	}
	status, err := e.status(ctx)
	if err != nil {
		return err
	}
	running := []string{only}
	var stopped []string
	for _, name := range slices.Sorted(maps.Keys(model.Services)) {
		s := model.Services[name]
		if name == only || s["build"] != nil || s["image"] != model.Services[only]["image"] {
			continue
		}
		if slices.ContainsFunc(status.Services, func(v Service) bool { return v.Service == name && v.State != "exited" && v.State != "created" }) {
			running = append(running, name)
		} else {
			stopped = append(stopped, name)
		}
	}
	flags := []string{"--no-deps", "--no-build", "--force-recreate"}
	if err := e.up(ctx, slices.Concat(flags, running)...); err != nil || len(stopped) == 0 {
		return err
	}
	_, err = e.compose(ctx, slices.Concat([]string{"up", "--no-start"}, flags, stopped)...)
	return err
}

func (e Experiment) build(ctx context.Context, only string) error {
	sources, err := e.buildSources(ctx, only)
	if err != nil {
		return err
	}
	if only == "" {
		err = e.up(ctx, "--build")
	} else {
		if _, err = e.compose(ctx, "build", only); err == nil {
			err = e.recreate(ctx, only)
		}
	}
	if err != nil {
		return err
	}
	return e.recordBuild(ctx, sources)
}
