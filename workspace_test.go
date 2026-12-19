package stacklab

import (
	"encoding/json"
	"os"
	"path/filepath"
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
