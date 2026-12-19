package stacklab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMetricsScopeNestedSelectorsToTheChosenExperiment(t *testing.T) {
	requests := make(chan url.Values, 2)
	dir, a, b := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/grafana/api/datasources/proxy/uid/mimir-1/api/v1/query" {
			t.Errorf("wrong instant query endpoint: %s", r.URL)
		}
		requests <- r.URL.Query()
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"job":"api"},"value":[123,"0.5"]}]}}`)
	})
	expr := `sum by(job) (rate(requests_total{status=~"5.."}[5m])) / sum by(job) (rate(requests_total[5m] offset 1m))`
	for _, e := range []Experiment{a, b} {
		raw := runCLI(t, dir, "metrics", e.Name, expr, "--json")
		q := <-requests
		got := q.Get("query")
		if strings.Count(got, fmt.Sprintf("stacklab_experiment=%q", e.Project)) != 2 ||
			!strings.Contains(got, `status=~"5.."`) || !strings.Contains(got, "offset 1m") || q.Get("limit") != "101" {
			t.Fatalf("unexpected PromQL query: %v", q)
		}
		if !strings.Contains(string(raw), `"value":[123,"0.5"]`) || !strings.Contains(string(raw), `"resultType":"vector"`) {
			t.Fatalf("missing sample: %s", raw)
		}
	}
}

func TestMetricsRangeUsesTheRequestedTimeAndCapsSeries(t *testing.T) {
	requests := make(chan url.Values, 1)
	dir, a, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/grafana/api/datasources/proxy/uid/mimir-1/api/v1/query_range" {
			t.Errorf("wrong range query endpoint: %s", r.URL)
		}
		requests <- r.URL.Query()
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"job":"api"},"values":[[123,"1"]]},{"metric":{"job":"worker"},"values":[[123,"2"]]}]}}`)
	})
	query := fmt.Sprintf(`up{stacklab_experiment=%q}`, a.Project)
	raw := runCLI(t, dir, "metrics", "a", query, "--since", "1h", "--step", "30s", "--limit", "1", "--json")
	q := <-requests
	start, _ := time.Parse(time.RFC3339Nano, q.Get("start"))
	end, _ := time.Parse(time.RFC3339Nano, q.Get("end"))
	if q.Get("query") != query || end.Sub(start) != time.Hour || q.Get("step") != "30" || q.Get("limit") != "2" {
		t.Fatalf("wrong range request: %v", q)
	}
	var result struct {
		Result    []json.RawMessage
		Truncated bool
	}
	if json.Unmarshal(raw, &result) != nil || !result.Truncated || len(result.Result) != 1 || !strings.Contains(string(result.Result[0]), "api") {
		t.Fatalf("expected one series: %s", raw)
	}
}

func TestMetricsRejectUnscopedOrInvalidQueriesBeforeContactingGrafana(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("sent invalid request: %s", r.URL)
	})
	for _, args := range [][]string{
		{`up or sum(rate(other{stacklab_experiment="another"}[1m]))`},
		{`up{stacklab_experiment=~".*"}`},
		{`up{stacklab_experiment!="other"}`},
		{"info(up)"}, {"1 + 1"}, {"up{"}, {"up", "--since", "0s"}, {"up", "--step", "1s"}, {"up", "--since", "1h", "--step", "1s"},
		{"up", "--limit", "1001"}, {"up", "--unknown"},
	} {
		telemetryFailure(t, dir, append([]string{"metrics", "a"}, args...)...)
	}
}

func TestMetricsRenderInstantSamplesInText(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"up","job":"api"},"value":[123,"1"]}]}}`)
	})
	if text := string(runCLI(t, dir, "metrics", "a", "up")); !strings.Contains(text, `up{job="api"}`) || !strings.Contains(text, "1") {
		t.Fatalf("expected a readable sample: %s", text)
	}
}

func TestMetricsPreserveSelectorsInsideSubqueriesAndAggregationParameters(t *testing.T) {
	got, err := scopedPromQL("experiment", `topk(scalar(sum(up)), max_over_time((a or {job="worker"})[2h:1m]))`)
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{`up{stacklab_experiment="experiment"}`, `a{stacklab_experiment="experiment"}`, `{job="worker",stacklab_experiment="experiment"}`} {
		if !strings.Contains(got, selector) {
			t.Fatalf("missing %s in %s", selector, got)
		}
	}
}

func TestMetricsChooseABoundedStepForLongRanges(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if step := r.URL.Query().Get("step"); step != "360" {
			t.Errorf("expected 240 intervals in a day, got step %q", step)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	})
	raw := runCLI(t, dir, "metrics", "b", "up", "--since", "24h", "--json")
	if !strings.Contains(string(raw), `"result":[]`) {
		t.Fatalf("missing empty result: %s", raw)
	}
}
