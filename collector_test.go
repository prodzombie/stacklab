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
	want := map[string]string{}
	addTarget := func(marker, project, service string) {
		t.Helper()
		want[marker] = project
		writeFile(t, filepath.Join(collector, marker+".log"), "marker-"+marker+"\n")
		fmt.Fprintf(&targets, `{
			__path__ = "/test/%s.log",
			__meta_docker_container_label_com_docker_compose_project = %q,
			__meta_docker_container_label_com_docker_compose_service = %q,
		},`, marker, project, service)
	}
	for _, e := range []Experiment{a, b} {
		raw, err := run(t.Context(), dir, "docker", "inspect", "--format", `{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}}`, containerID(t, e, "job"))
		if err != nil {
			t.Fatal(err)
		}
		project, service, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
		if project != e.Project {
			t.Fatalf("unexpected Compose project %q", project)
		}
		addTarget(e.Name, project, service)
	}
	addTarget("trial", a.Project+"-trial-1234", "job")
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
			for marker, project := range want {
				if strings.Contains(line, "marker-"+marker) && strings.Contains(line, project) &&
					strings.Contains(line, "stacklab_experiment") && strings.Contains(line, "stacklab_service") && strings.Contains(line, "job") {
					seen[marker] = true
				}
			}
		}
		if len(seen) == len(want) {
			return
		}
	}
	t.Fatalf("missing experiment labels in Alloy output: %s", logs)
}
