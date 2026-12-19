package stacklab

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAlloyIdentifiesTheSameServiceInTwoExperiments(t *testing.T) {
	dir := dockerStack(t, trialStack)
	a := startExperiment(t, dir, "a")
	b := startExperiment(t, dir, "b")
	collector := t.TempDir()
	module, err := os.ReadFile("example/stacklab.alloy")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(collector, "stacklab.alloy"), string(module))
	var targets strings.Builder
	for _, e := range []Experiment{a, b} {
		raw, err := run(t.Context(), dir, "docker", "inspect", "--format", `{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}}`, containerID(t, e, "job"))
		if err != nil {
			t.Fatal(err)
		}
		project, service, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
		writeFile(t, filepath.Join(collector, e.Name+".log"), "marker-"+e.Name+"\n")
		fmt.Fprintf(&targets, `{
			__path__ = "/test/%s.log",
			__meta_docker_container_label_com_docker_compose_project = %q,
			__meta_docker_container_label_com_docker_compose_service = %q,
		},`, e.Name, project, service)
	}
	writeFile(t, filepath.Join(collector, "test.alloy"), `
import.file "stacklab" {
	filename = "/test/stacklab.alloy"
}
stacklab.targets "docker" {
	input = [`+targets.String()+`]
}
loki.source.file "test" {
	targets = stacklab.targets.docker.output
	forward_to = [loki.echo.test.receiver]
}
loki.echo "test" {}
`)
	id, err := run(t.Context(), dir, "docker", "run", "-d", "-v", collector+":/test:ro",
		"docker.io/grafana/alloy:v1.11.3", "run", "--disable-reporting", "--storage.path=/tmp/alloy", "/test/test.alloy")
	if err != nil {
		t.Fatal(err)
	}
	container := strings.TrimSpace(string(id))
	defer run(t.Context(), dir, "docker", "rm", "-f", container)
	var logs []byte
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		logs, err = exec.CommandContext(t.Context(), "docker", "logs", container).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for line := range strings.Lines(string(logs)) {
			for _, e := range []Experiment{a, b} {
				if strings.Contains(line, "marker-"+e.Name) && strings.Contains(line, e.Project) &&
					strings.Contains(line, "stacklab_experiment") && strings.Contains(line, "stacklab_service") && strings.Contains(line, "job") {
					seen[e.Name] = true
				}
			}
		}
		if len(seen) == 2 {
			return
		}
	}
	t.Fatalf("missing experiment labels in Alloy output: %s", logs)
}
