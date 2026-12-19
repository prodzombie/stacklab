package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotKeepsEachRepositoryRevision(t *testing.T) {
	dir := exampleRepositories(t)
	want := map[string]string{}
	for _, name := range []string{"api", "worker"} {
		want[name] = jj(t, filepath.Join(dir, name), "log", "-r", "@", "--no-graph", "-T", "commit_id")
	}
	output := runCLI(t, dir, "snapshot", "baseline", "--json")
	writeFile(t, filepath.Join(dir, "api", "version"), "second")
	jj(t, filepath.Join(dir, "api"), "status")
	data, err := os.ReadFile(filepath.Join(dir, ".stacklab", "snapshots", "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{output, data} {
		var saved struct{ Revisions map[string]string }
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		for name, revision := range want {
			if len(revision) != 40 || saved.Revisions[name] != revision {
				t.Errorf("snapshot %s = %q, want %q", name, saved.Revisions[name], revision)
			}
		}
	}
}

func exampleRepositories(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories:\n  api: api\n  worker: worker\n")
	for _, name := range []string{"api", "worker"} {
		jj(t, dir, "git", "init", "--colocate", name)
		writeFile(t, filepath.Join(dir, name, "version"), "first")
	}
	return dir
}

func jj(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("jj", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("jj %v: %v: %s", args, err, &stderr)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func runCLI(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	cli := CLI{Directory: dir, Stdout: &out}
	if err := cli.Run(context.Background(), args...); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out.Bytes()
}

func TestGeneratedStateStaysOutOfTheParentRepository(t *testing.T) {
	dir := exampleRepositories(t)
	jj(t, dir, "git", "init", "--colocate")
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	files := jj(t, dir, "file", "list")
	if strings.Contains(files, ".stacklab/") {
		t.Fatalf("jj tracked private experiment state:\n%s", files)
	}
}
