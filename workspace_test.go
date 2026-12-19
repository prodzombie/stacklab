package stacklab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditingOneExperimentLeavesTheOtherAtTheSavedRevision(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	writeFile(t, filepath.Join(dir, "api", "version"), "later")
	jj(t, filepath.Join(dir, "api"), "status")

	a := createExperiment(t, dir, "a")
	b := createExperiment(t, dir, "b")
	writeFile(t, filepath.Join(a, "api", "version"), "variant")
	jj(t, filepath.Join(a, "api"), "status")
	for path, want := range map[string]string{
		filepath.Join(a, "api"):    "variant",
		filepath.Join(b, "api"):    "first",
		filepath.Join(b, "worker"): "first",
		filepath.Join(dir, "api"):  "later",
	} {
		got, err := os.ReadFile(filepath.Join(path, "version"))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", path, got, err, want)
		}
		jj(t, path, "status")
	}
}

func createExperiment(t *testing.T, dir, name string) string {
	t.Helper()
	raw := runCLI(t, dir, "create", name, "--from", "baseline", "--json")
	var experiment struct{ Directory string }
	if err := json.Unmarshal(raw, &experiment); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(experiment.Directory) {
		t.Fatalf("no absolute workspace path in %s", raw)
	}
	return experiment.Directory
}

func TestMissingRevisionLeavesNoPartialExperiment(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	file := filepath.Join(dir, ".stacklab", "snapshots", "baseline.json")
	var original Snapshot
	if err := readJSON(file, &original); err != nil {
		t.Fatal(err)
	}
	saved := original.Revisions["worker"]
	for _, revision := range []string{"@", strings.Repeat("f", 40)} {
		original.Revisions["worker"] = revision
		if err := replaceJSON(file, original); err != nil {
			t.Fatal(err)
		}
		err := (CLI{Directory: dir}).Run(t.Context(), "create", "a", "--from", "baseline")
		if err == nil || !strings.Contains(err.Error(), "worker") {
			t.Fatalf("expected a missing worker revision error for %s, got %v", revision, err)
		}
		e, _ := experimentAt(dir, "a")
		if _, err := os.Stat(e.Directory); !os.IsNotExist(err) {
			t.Fatalf("partial directory for invalid revision %s", revision)
		}
		for _, repo := range []string{"api", "worker"} {
			workspaces := jj(t, filepath.Join(dir, repo), "workspace", "list")
			if strings.Contains(workspaces, e.Project) {
				t.Fatalf("partial workspace for %s: %s", repo, workspaces)
			}
		}
	}
	original.Revisions["worker"] = saved
	if err := replaceJSON(file, original); err != nil {
		t.Fatal(err)
	}
	createExperiment(t, dir, "a")
}
