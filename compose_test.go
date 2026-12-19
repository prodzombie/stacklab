package stacklab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeUsesTheExperimentSourcesAndPrivatePorts(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  api:
    build: ./api
    image: shared:dev
    container_name: shared
    ports: ["8080:80"]
    volumes: ["./worker:/worker:ro"]
    command: ["echo", "$$HOME"]
  db:
    image: postgres:16-alpine
    volumes: ["db:/var/lib/postgresql/data"]
volumes:
  db:
`)
	runCLI(t, dir, "snapshot", "baseline")
	a := createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	raw, err := e.compose(t.Context(), "config", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var model struct {
		Services map[string]struct {
			Build struct{ Context string }
			Image string
			Name  string `json:"container_name"`
			Ports []struct {
				Host      string `json:"host_ip"`
				Target    int
				Published string
			}
			Volumes []struct{ Source string }
			Command []string
		}
		Volumes map[string]struct{ Name string }
	}
	if err := json.Unmarshal(raw, &model); err != nil {
		t.Fatal(err)
	}
	api := model.Services["api"]
	if api.Build.Context != filepath.Join(a, "api") || api.Volumes[0].Source != filepath.Join(a, "worker") {
		t.Fatalf("shared sources: %+v", api)
	}
	if api.Name != "" || api.Image != "localhost/"+e.Project+"-api:dev" {
		t.Errorf("shared name or image: %+v", api)
	}
	if len(api.Ports) != 1 || api.Ports[0].Published != "" || api.Ports[0].Target != 80 || api.Ports[0].Host != "127.0.0.1" {
		t.Errorf("ports: %+v", api.Ports)
	}
	if model.Volumes["db"].Name != e.Project+"_db" {
		t.Errorf("shared volume: %+v", model.Volumes)
	}
	if api.Command[1] != "$$HOME" {
		t.Errorf("command interpolated twice: %q", api.Command)
	}
}

func TestComposeRejectsSharedResourcesBeforeStartingContainers(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, config, problem string }{
		{"host network", "    network_mode: host", "network_mode"},
		{"external network", "networks:\n  default:\n    external: true", "network"},
		{"explicit volume name", "    volumes: [data:/data]\nvolumes:\n  data:\n    name: shared", "volume"},
		{"external volume", "    volumes: [data:/data]\nvolumes:\n  data:\n    external: true", "volume"},
		{"host mount", "    volumes: [/tmp:/shared]", "outside"},
		{"shared local driver", "    volumes: [data:/data]\nvolumes:\n  data:\n    driver_opts: {type: none, o: bind, device: /tmp}", "volume"},
		{"absolute Dockerfile", "    build: {context: ./api, dockerfile: /tmp/Dockerfile}", "dockerfile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    image: alpine\n"+tc.config+"\n")
			if err := e.prepare(t.Context(), dir); err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("expected a %q error, got %v", tc.problem, err)
			}
		})
	}
}

func TestMountCannotFollowASymlinkOutsideItsWorkspace(t *testing.T) {
	dir := exampleRepositories(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "api", "shared")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "compose.yaml"), "services:\n  api:\n    image: alpine:3.21\n    volumes: [./api/shared:/shared]\n")
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "shared") {
		t.Fatalf("expected unsafe mount to be rejected, got %v", err)
	}
}
