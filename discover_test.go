package stacklab

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscoverScopesLogAndMetricMetadataToOneExperiment(t *testing.T) {
	requests := make(chan string, 5)
	dir, _, b := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, _ := time.Parse(time.RFC3339Nano, q.Get("start"))
		end, _ := time.Parse(time.RFC3339Nano, q.Get("end"))
		if end.Sub(start) != 2*time.Hour {
			t.Errorf("unexpected discovery window: %v", q)
		}
		key := "match[]"
		path := strings.TrimPrefix(r.URL.Path, "/grafana/api/datasources/proxy/uid/")
		if strings.HasPrefix(path, "logs-1/") {
			key = "query"
		}
		requests <- q.Get(key)
		items, ok := map[string]string{
			"logs-1/loki/api/v1/labels":                        `["level","stacklab_service"]`,
			"logs-1/loki/api/v1/label/stacklab_service/values": `["worker","api"]`,
			"mimir-1/api/v1/labels":                            `["route","method"]`,
			"mimir-1/api/v1/label/__name__/values":             `["up","http_requests_total"]`,
			"mimir-1/api/v1/label/stacklab_service/values":     `["api","db"]`,
		}[path]
		if !ok {
			t.Errorf("unexpected discovery request: %s", path)
		}
		fmt.Fprintf(w, `{"status":"success","data":%s}`, items)
	})
	raw := runCLI(t, dir, "discover", "b", "--since", "2h", "--json")
	want := `{"services":["api","db","worker"],"metrics":["http_requests_total","up"],"log_labels":["level","stacklab_service"],"metric_labels":["method","route"]}`
	if strings.TrimSpace(string(raw)) != want {
		t.Fatalf("unexpected discovery: %s", raw)
	}
	close(requests)
	for selector := range requests {
		if selector != fmt.Sprintf(`{stacklab_experiment=%q}`, b.Project) {
			t.Fatalf("metadata requested for wrong experiment: %s", selector)
		}
	}
}

func TestDiscoverUsesOnlyConfiguredDataSourcesAndAcceptsEmptyResults(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/loki/") {
			t.Errorf("unexpected data source: %s", r.URL)
		}
		fmt.Fprint(w, `{"status":"success","data":[]}`)
	})
	path := filepath.Join(dir, "stacklab.yaml")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(contents), "  prometheus_uid: mimir-1\n", "", 1))
	raw := runCLI(t, dir, "discover", "a", "--json")
	if strings.TrimSpace(string(raw)) != `{"services":[],"metrics":[],"log_labels":[],"metric_labels":[]}` {
		t.Fatalf("expected empty discovery: %s", raw)
	}
	if err := telemetryFailure(t, dir, "discover", "a", "--since", "-2m"); !strings.Contains(err, "since") {
		t.Fatal(err)
	}
}
