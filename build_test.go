package stacklab

import (
	"path/filepath"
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
