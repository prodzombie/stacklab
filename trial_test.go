package stacklab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const trialStack = `services:
  job:
    image: alpine:3.21
    command: ["sleep","300"]
    volumes: ["jobs:/jobs"]
volumes:
  jobs:
`

func TestTrialStartsFreshAndLeavesExistingDataUntouched(t *testing.T) {
	dir := dockerStack(t, trialStack)
	a := startExperiment(t, dir, "a")
	original := containerID(t, a, "job")
	_, err := a.compose(t.Context(), "exec", "-T", "job", "touch", "/jobs/used")
	if err != nil {
		t.Fatal(err)
	}
	s := Scenario{Service: "job", Command: []string{"sh", "-c", `test ! -e /jobs/used && touch /jobs/used && echo '{"jobs":1}'`}, Timeout: 15 * time.Second}
	for range 2 {
		m, err := a.trial(t.Context(), s)
		if err != nil || m.Metrics["jobs"] != 1 || len(m.Resources) == 0 {
			t.Fatalf("missing seed reset or stats: %+v, %v", m, err)
		}
	}
	if containerID(t, a, "job") != original {
		t.Fatal("the live service was restarted")
	}
	if _, err := a.compose(t.Context(), "exec", "-T", "job", "test", "-e", "/jobs/used"); err != nil {
		t.Fatal("the live volume was reset")
	}
	matches, err := filepath.Glob(filepath.Join(a.Directory, "trial-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("found temporary project directories: %s (%v)", strings.Join(matches, ", "), err)
	}
}

func TestAgentCanCompareExperimentsAndKeepTheReport(t *testing.T) {
	dir := dockerStack(t, strings.Replace(trialStack, "    image:", "    environment:\n      DELAY: \"${DELAY}\"\n    image:", 1))
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
scenarios:
  batch:
    service: job
    command:
      - sh
      - -c
      - 'test ! -e /jobs/seen && touch /jobs/seen && sleep "$DELAY" && echo "{\"pause\":$DELAY}"'
    timeout: 15s
`)
	t.Setenv("DELAY", "0")
	a := startExperiment(t, dir, "a")
	t.Setenv("DELAY", "1")
	b := startExperiment(t, dir, "b")
	raw := runCLI(t, dir, "compare", "a", "b", "--scenario", "batch", "--json")
	var report struct {
		Scenario string
		Host     struct {
			CPUs         int
			Memory       int64 `json:"memory_bytes"`
			Architecture string
		}
		Running []string
		Change  float64 `json:"change_percent"`
		A, B    Variant
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Scenario != "batch" || report.Host.CPUs == 0 || report.Host.Memory == 0 || report.Host.Architecture == "" || strings.Join(report.Running, ",") != "a,b" {
		t.Fatalf("missing context: %s", raw)
	}
	if report.Change <= 0 || report.B.Metrics["pause"].Median != 1 || len(report.A.Runs) != 10 || len(report.B.Runs) != 10 {
		t.Fatalf("missing slowdown: %s", raw)
	}
	for _, e := range []Experiment{a, b} {
		data, err := os.ReadFile(filepath.Join(e.Directory, "comparison.json"))
		if err != nil || string(data) != string(raw) {
			t.Errorf("missing result for %s: %v", e.Name, err)
		}
	}
}
