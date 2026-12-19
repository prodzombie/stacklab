package stacklab

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportIncludesTheImageButNoLocalCredentialsOrSourcePaths(t *testing.T) {
	dir := dockerStack(t, `services:
  job:
    image: alpine:3.21
    command: ["sleep","300"]
    environment:
      TOKEN: ${LOCAL_TOKEN}
      MODE: development
`)
	t.Setenv("LOCAL_TOKEN", "secret-which-must-stay-local")
	t.Setenv("STACKLAB_GRAFANA_TOKEN", "grafana-credential-for-local-queries")
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
public_environment: ["job.MODE"]
observability:
  grafana_url: https://local-grafana.example.org
  loki_uid: local-logs
scenarios:
  inspect:
    service: job
    command: ["printenv","MODE"]
    timeout: 10s
`)
	e := startExperiment(t, dir, "a")
	raw := runCLI(t, dir, "export", "a", "-o", "a.tar.gz", "--json")
	if !bytes.Contains(raw, []byte("STACKLAB_JOB_TOKEN")) || bytes.Contains(raw, []byte(os.Getenv("LOCAL_TOKEN"))) {
		t.Fatalf("missing required input or leaked token: %s", raw)
	}
	f, err := os.Open(filepath.Join(dir, "a.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	header, err := tr.Next()
	if err != nil || header.Name != "manifest.json" {
		t.Fatalf("bad manifest: %v %v", header, err)
	}
	data, err := io.ReadAll(tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{dir, e.Project, os.Getenv("LOCAL_TOKEN"), os.Getenv("STACKLAB_GRAFANA_TOKEN"), "local-grafana.example.org", "local-logs"} {
		if bytes.Contains(data, []byte(value)) {
			t.Fatalf("nonportable value %q in manifest", value)
		}
	}
	var manifest struct {
		Base      Snapshot
		Scenarios map[string]Scenario
		Platform  string
		Images    map[string]string
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Base.Revisions["api"] != e.Base.Revisions["api"] || manifest.Scenarios["inspect"].Service != "job" || manifest.Platform == "" || !bytes.Contains(data, []byte("development")) {
		t.Fatalf("missing inputs: %s", data)
	}
	image, err := tr.Next()
	if err != nil || !strings.HasPrefix(image.Name, "images/") || image.Size < 1024 || len(manifest.Images["job"]) < 64 {
		t.Fatalf("missing Docker image: %v %v", image, err)
	}
	payload, err := io.ReadAll(tr)
	if err != nil || bytes.Contains(payload, []byte(os.Getenv("LOCAL_TOKEN"))) {
		t.Fatalf("unsafe image payload: %v", err)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("unexpected archive entry: %v", err)
	}
}

func TestPrivateEnvironmentValuesCannotReappearInExportedCommands(t *testing.T) {
	token := "private-credential"
	m := manifest{Compose: composeModel{Services: map[string]object{
		"api":    {"environment": object{"TOKEN": token}},
		"worker": {"command": []any{"request", "--header=Bearer " + token}},
	}}}
	err := m.portableEnvironment(nil)
	if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("expected a safe reference to TOKEN, got %v", err)
	}
}

func TestReplayRestoresAnImageWithoutTheOriginalRepositoryOrTag(t *testing.T) {
	dir := dockerStack(t, `services:
  job:
    build: ./api
    command: ["sleep","300"]
    environment: {TOKEN: original}
    volumes: ["jobs:/jobs"]
volumes:
  jobs:
`)
	writeFile(t, filepath.Join(dir, "api", "Dockerfile"), "FROM alpine:3.21\nCOPY version /version\n")
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
scenarios:
  inspect:
    service: job
    command: ["cat","/version"]
    timeout: 15s
`)
	runCLI(t, dir, "snapshot", "source")
	runCLI(t, dir, "create", "original", "--from", "source")
	e, err := loadExperiment(dir, "original")
	if err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, e)
	writeFile(t, filepath.Join(e.Directory, "api", "version"), "built")
	runCLI(t, dir, "up", "original")
	writeFile(t, filepath.Join(e.Directory, "api", "version"), "next")
	target := t.TempDir()
	bundle := filepath.Join(target, "replay.tar.gz")
	runCLI(t, dir, "export", "original", "-o", bundle)
	runCLI(t, dir, "down", "original")
	if _, err := run(t.Context(), dir, "docker", "image", "rm", "localhost/"+e.Project+"-job:dev"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STACKLAB_JOB_TOKEN", "receiver")
	raw := runCLI(t, target, "replay", bundle, "--json")
	var status Status
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	replay, err := loadExperiment(target, status.Name)
	if err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, replay)
	if status.Name != "original" || status.Project == e.Project || len(status.Services) != 1 {
		t.Fatalf("bad replay: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(replay.Directory, "api")); !os.IsNotExist(err) {
		t.Fatal("unexpected source checkout")
	}
	if out, err := replay.compose(t.Context(), "exec", "-T", "job", "printenv", "TOKEN"); err != nil || strings.TrimSpace(string(out)) != "receiver" {
		t.Fatalf("missing receiver env: %s, %v", out, err)
	}
	runCLI(t, target, "down", status.Name)
	runCLI(t, target, "up", status.Name)
	out := runCLI(t, target, "run", status.Name, "--scenario", "inspect", "--json")
	if !bytes.Contains(out, []byte(`"output":"built"`)) {
		t.Fatalf("expected the archived build: %s", out)
	}
}
