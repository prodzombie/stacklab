package stacklab

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestScenarioPassesArgumentsLiterallyAndCollectsJSONMetrics(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
scenarios:
  processing:
    service: worker
    command: ["/worker", "run with spaces", "$HOME"]
    timeout: 3s
`)
	c, err := readConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	scenario := c.Scenarios["processing"]
	if scenario.Timeout != 3*time.Second || scenario.Service != "worker" || len(scenario.Command) != 3 || scenario.Command[2] != "$HOME" {
		t.Fatalf("bad command: %+v", scenario)
	}
	result := measure(t.Context(), scenario, func(context.Context) ([]byte, error) { return []byte("{\"jobs\":100,\"total\":5050}\n"), nil })
	if result.Metrics["total"] != 5050 || result.ExitCode != 0 || result.Duration <= 0 {
		t.Fatalf("bad measurement: %+v", result)
	}
}

func TestAgentCanRunTheExampleScenario(t *testing.T) {
	dir := setupExample(t)
	startExperiment(t, dir, "a")
	raw := runCLI(t, dir, "run", "a", "--scenario", "processing", "--json")
	var report struct {
		Metrics  map[string]float64
		ExitCode int           `json:"exit_code"`
		Duration time.Duration `json:"duration_ns"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.ExitCode != 0 || report.Duration <= 0 || report.Metrics["total"] != 5050 || report.Metrics["latency_ms"] <= 0 {
		t.Fatalf("unexpected report: %s", raw)
	}
}
