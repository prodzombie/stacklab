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
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
public_environment: ["job.MODE"]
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
	for _, value := range []string{dir, e.Project, os.Getenv("LOCAL_TOKEN")} {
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
