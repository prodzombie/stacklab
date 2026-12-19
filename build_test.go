package stacklab

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildRecordsTheWorkspaceRevisionInsteadOfTheOriginalSnapshot(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    build: ./api\n  worker:\n    build: ./worker\n")
	runCLI(t, dir, "snapshot", "baseline")
	a := createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(a, "api", "version"), "built")
	writeFile(t, filepath.Join(a, "worker", "version"), "not built")
	got, err := e.buildSources(t.Context(), "api")
	if err != nil {
		t.Fatal(err)
	}
	revision := jj(t, filepath.Join(a, "api"), "log", "-r", "@", "--no-graph", "-T", "commit_id")
	if len(got) != 1 || got["api"].Repository != "api" || got["api"].Commit != revision || got["api"].Commit == e.Base.Revisions["api"] {
		t.Fatalf("expected the new API commit, got %+v", got)
	}
	if err := e.recordBuild(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(a, "api", "version"), "edited later")
	if err := e.recordBuild(t.Context(), got); err == nil {
		t.Fatal("accepted a workspace modified while building")
	}
	var saved map[string]BuildSource
	if err := readJSON(filepath.Join(a, "builds.json"), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["api"].Commit != revision {
		t.Fatalf("lost the original build: %+v", saved)
	}
}

func TestBrokenBuildKeepsTheLastWorkingConfigurationAndContainer(t *testing.T) {
	dir := dockerStack(t, trialStack)
	a := startExperiment(t, dir, "a")
	original := containerID(t, a, "job")
	path := filepath.Join(a.Directory, "compose.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(a.Directory, "api", "Dockerfile"), "THIS_IS_NOT_A_DOCKERFILE\n")
	writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  job:\n    build: ./api\n")
	err = (CLI{Directory: dir}).Run(t.Context(), "up", "a")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "dockerfile") {
		t.Fatalf("expected a Dockerfile error: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("lost last working configuration: %s (%v)", after, err)
	}
	if got := containerID(t, a, "job"); got != original {
		t.Fatalf("build failure replaced %s with %s", original, got)
	}
}
