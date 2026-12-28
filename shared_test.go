package stacklab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sharedStack(t *testing.T) (dir, shared string) {
	t.Helper()
	dir = exampleRepositories(t)
	shared = filepath.Join(dir, "fixtures")
	if err := os.MkdirAll(filepath.Join(shared, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api, worker: worker}\nshared: [fixtures]\n")
	runCLI(t, dir, "snapshot", "baseline")
	return dir, shared
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestSharedDirectoriesAreMountedReadOnly(t *testing.T) {
	dir, shared := sharedStack(t)
	var created Experiment
	if err := json.Unmarshal(runCLI(t, dir, "create", "a", "--from", "baseline", "--json"), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Shared) != 1 || created.Shared[0] != resolved(t, shared) {
		t.Fatalf("missing shared directories: %+v", created.Shared)
	}
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api, worker: worker}\n")
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  api:
    image: alpine
    volumes:
      - ./fixtures:/all
      - type: bind
        source: ./fixtures/nested
        target: /nested
        bind: {propagation: shared, selinux: z}
`)
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	var model composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
		t.Fatal(err)
	}
	mounts := entries(model.Services["api"], "volumes")
	for i, source := range []string{shared, filepath.Join(shared, "nested")} {
		v := mounts[i]
		options, _ := v["bind"].(object)
		if v["source"] != resolved(t, source) || v["read_only"] != true || options["propagation"] != nil || options["selinux"] != nil || options["create_host_path"] != false {
			t.Errorf("unsafe mount: %+v", v)
		}
	}
	raw := runCLI(t, dir, "down", "a", "--json")
	var status Status
	if err := json.Unmarshal(raw, &status); err != nil || len(status.Shared) != 1 {
		t.Errorf("missing shared directories in %s: %v", raw, err)
	}
	if _, err := e.freshModel(); err == nil || !strings.Contains(err.Error(), "host mount") {
		t.Errorf("trial accepted a shared mount: %v", err)
	}
	err = (CLI{Directory: dir}).Run(t.Context(), "export", "a", "-o", "a.tar.gz")
	if err == nil || !strings.Contains(err.Error(), "host mount") {
		t.Errorf("export accepted a shared mount: %v", err)
	}
}

func TestSharedDirectoriesCannotBeUsedToReachOtherHostFiles(t *testing.T) {
	dir, shared := sharedStack(t)
	outside := t.TempDir()
	for link, target := range map[string]string{"escape": outside, "up": "..", "source": filepath.Join(dir, "api")} {
		if err := os.Symlink(target, filepath.Join(shared, link)); err != nil {
			t.Fatal(err)
		}
	}
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	mount := func(source string) error {
		writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    image: alpine\n    volumes: [\""+source+":/data\"]\n")
		return e.prepare(t.Context(), dir)
	}
	for _, source := range []string{"./fixtures/escape", "./fixtures/up", "./fixtures/up/compose.yaml", "./fixtures/../compose.yaml", outside} {
		if err := mount(source); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("mounted %s: %v", source, err)
		}
	}
	if err := mount("./fixtures/missing"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("mounted a missing source: %v", err)
	}
	if err := os.Rename(shared, shared+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, shared); err != nil {
		t.Fatal(err)
	}
	if err := mount("./fixtures"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("followed a replaced shared directory: %v", err)
	}
}

func TestSharedDirectoriesDoNotApplyToBuildContexts(t *testing.T) {
	dir, _ := sharedStack(t)
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    build: ./fixtures\n")
	if err := e.prepare(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("built from a shared directory: %v", err)
	}
}

func TestSharedDirectoryInsideARepositoryReplacesTheWorkspaceForItsMounts(t *testing.T) {
	dir := exampleRepositories(t)
	data := filepath.Join(dir, "api", "data")
	if err := os.MkdirAll(filepath.Join(data, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api, worker: worker}\nshared: [api/data]\n")
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  api:
    image: alpine
    volumes:
      - ./api:/repo
      - ./api/data:/data
      - ./api/data/nested:/nested
`)
	if err := e.prepare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	var model composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
		t.Fatal(err)
	}
	mounts := entries(model.Services["api"], "volumes")
	if mounts[0]["source"] != filepath.Join(e.Directory, "api") || mounts[0]["read_only"] == true {
		t.Errorf("the repository is not mounted from its workspace: %+v", mounts[0])
	}
	for i, source := range []string{data, filepath.Join(data, "nested")} {
		if v := mounts[i+1]; v["source"] != resolved(t, source) || v["read_only"] != true {
			t.Errorf("not the shared directory, read-only: %+v", v)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(data, "escape")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    image: alpine\n    volumes: [\"./api/data/escape:/data\"]\n")
	if err := e.prepare(t.Context(), dir); err == nil {
		t.Error("followed a symlink out of the shared directory")
	}
}

func TestInvalidSharedDirectoriesAreRejected(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "file"), "")
	if err := os.Mkdir(filepath.Join(dir, "api", "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "api"), filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ shared, problem string }{
		{"missing", "missing"},
		{"file", "not a directory"},
		{`""`, "empty"},
		{".", "contains repository"},
		{"api", "contains repository"},
		{"alias", "contains repository"},
	} {
		writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api, worker: worker}\nshared: ["+tc.shared+"]\n")
		if _, err := readConfig(dir); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("shared %s: %v", tc.shared, err)
		}
	}
}

func TestContainersCannotWriteToASharedDirectory(t *testing.T) {
	dir := dockerStack(t, `services:
  job:
    image: alpine:3.21
    command: ["sleep","300"]
    volumes: ["./fixtures:/fixtures"]
`)
	if err := os.Mkdir(filepath.Join(dir, "fixtures"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "fixtures", "seed"), "host")
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api, worker: worker}\nshared: [fixtures]\n")
	a := startExperiment(t, dir, "a")
	if out, err := a.compose(t.Context(), "exec", "-T", "job", "cat", "/fixtures/seed"); err != nil || string(out) != "host" {
		t.Fatalf("missing shared file: %q, %v", out, err)
	}
	if _, err := a.compose(t.Context(), "exec", "-T", "job", "touch", "/fixtures/written"); err == nil {
		t.Fatal("wrote to the host")
	}
}
