package stacklab

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSharedGrafanaSeparatesLiveExperimentsAndComparisonTrials(t *testing.T) {
	dir := dockerStack(t, trialStack)
	a := startExperiment(t, dir, "a")
	b := startExperiment(t, dir, "b")
	measurement, err := a.trial(t.Context(), Scenario{Service: "job", Command: []string{"true"}, Timeout: 10 * time.Second})
	if err != nil || len(measurement.Resources) != 1 {
		t.Fatalf("missing trial container: %+v %v", measurement, err)
	}
	trial := strings.TrimSuffix(measurement.Resources[0].Container, "-job-1")
	if !strings.HasPrefix(trial, a.Project+"-trial-") || trial == measurement.Resources[0].Container {
		t.Fatalf("unexpected trial project: %s", trial)
	}
	grafanaURL, token := sharedGrafana(t, a.Project, b.Project, trial)
	t.Setenv("STACKLAB_GRAFANA_TOKEN", token)
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api, worker: worker}
observability:
  grafana_url: `+grafanaURL+`
  loki_uid: test-loki
  prometheus_uid: test-prometheus
`)
	for _, e := range []Experiment{a, b} {
		var logs logResult
		raw := runCLI(t, dir, "logs", e.Name, "job", "--search", "same message", "--json")
		if json.Unmarshal(raw, &logs) != nil || len(logs.Entries) != 1 || logs.Entries[0].Labels["stacklab_experiment"] != e.Project {
			t.Fatalf("wrong streams for %s: %s", e.Name, raw)
		}
		var series struct {
			Result []struct{ Metric map[string]string }
		}
		raw = runCLI(t, dir, "metrics", e.Name, "up", "--json")
		if json.Unmarshal(raw, &series) != nil || len(series.Result) != 1 || series.Result[0].Metric["stacklab_experiment"] != e.Project {
			t.Fatalf("wrong series for %s: %s", e.Name, raw)
		}
		var info discovery
		raw = runCLI(t, dir, "discover", e.Name, "--json")
		if json.Unmarshal(raw, &info) != nil || strings.Join(info.Services, ",") != "job" || len(info.Metrics) == 0 || len(info.LogLabels) == 0 || strings.Contains(string(raw), "trial_only") {
			t.Fatalf("unexpected discovery for %s: %s", e.Name, raw)
		}
	}
}

func sharedGrafana(t *testing.T, projects ...string) (string, string) {
	t.Helper()
	e := Experiment{Directory: t.TempDir(), Project: projects[0] + "-observer"}
	config := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.Directory, name), []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var targets strings.Builder
	var streams []string
	for _, project := range projects {
		labels := map[string]string{"stacklab_experiment": project, "stacklab_service": "job"}
		if strings.Contains(project, "-trial-") {
			labels["trial_only"] = "true"
		}
		encoded, err := json.Marshal(labels)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&targets, "      - targets: ['localhost:9090']\n        labels: %s\n", encoded)
		streams = append(streams, fmt.Sprintf(`{"stream":%s,"values":[["%d","same message"]]}`, encoded, time.Now().Add(-time.Second).UnixNano()))
	}
	config("prometheus.yml", `scrape_configs:
  - job_name: test
    scrape_interval: 1s
    scrape_timeout: 1s
    static_configs:
`+targets.String())
	config("datasources.yaml", `apiVersion: 1
datasources:
  - {name: Logs, uid: test-loki, type: loki, access: proxy, url: 'http://loki:3100'}
  - {name: Metrics, uid: test-prometheus, type: prometheus, access: proxy, url: 'http://prometheus:9090'}
`)
	password := rand.Text()
	model := composeModel{Services: map[string]object{
		"grafana": {
			"image":       "docker.io/grafana/grafana:12.3.0",
			"environment": object{"GF_SECURITY_ADMIN_PASSWORD": password, "GF_ANALYTICS_REPORTING_ENABLED": "false", "GF_ANALYTICS_CHECK_FOR_UPDATES": "false"},
			"ports":       []string{"127.0.0.1::3000"},
			"volumes":     []string{"./datasources.yaml:/etc/grafana/provisioning/datasources/test.yaml:ro"},
		},
		"loki":       {"image": "docker.io/grafana/loki:3.5.5", "ports": []string{"127.0.0.1::3100"}},
		"prometheus": {"image": "docker.io/prom/prometheus:v3.9.1", "volumes": []string{"./prometheus.yml:/etc/prometheus/prometheus.yml:ro"}},
	}}
	if err := saveNew(filepath.Join(e.Directory, "compose.json"), model); err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, e)
	if _, err := e.compose(t.Context(), "up", "-d"); err != nil {
		t.Fatal(err)
	}
	base := "http://" + endpoint(t, e, "grafana")
	loki := "http://" + endpoint(t, e, "loki")
	client := http.Client{Timeout: 5 * time.Second}
	for _, url := range []string{base + "/api/health", loki + "/ready"} {
		deadline := time.Now().Add(time.Minute)
		for {
			resp, err := client.Get(url)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("service did not become ready at %s: %v", url, err)
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	post := func(url, body string, target any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(url, base+"/") {
			req.SetBasicAuth("admin", password)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			message, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			t.Fatalf("%s returned %d: %s", url, resp.StatusCode, message)
		}
		if target != nil {
			if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
				t.Fatal(err)
			}
		}
	}
	var account struct{ ID int }
	var token struct{ Key string }
	post(base+"/api/serviceaccounts", `{"name":"agent","role":"Viewer"}`, &account)
	post(fmt.Sprintf("%s/api/serviceaccounts/%d/tokens", base, account.ID), `{"name":"test","secondsToLive":300}`, &token)
	post(loki+"/loki/api/v1/push", `{"streams":[`+strings.Join(streams, ",")+`]}`, nil)
	return base, token.Key
}
