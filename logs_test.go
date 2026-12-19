package stacklab

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLogsSearchEachExperimentsServiceThroughGrafana(t *testing.T) {
	requests := make(chan url.Values, 2)
	dir, a, b := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/grafana/api/datasources/proxy/uid/logs-1/loki/api/v1/query_range" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		requests <- q
		project := strings.Split(q.Get("query")+`"`, `"`)[1]
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"streams","result":[
			{"stream":{"stacklab_experiment":%q,"stacklab_service":"api"},"values":[["1000000000","first"]]},
			{"stream":{"stacklab_experiment":%q,"stacklab_service":"api"},"values":[["2000000000","second",{"trace_id":"abc"}]]}
		]}}`, project, project)
	})
	for _, e := range []Experiment{a, b} {
		raw := runCLI(t, dir, "logs", e.Name, "api", "--search", `x" |= "y`, "--since", "2m", "--limit", "1", "--json")
		q := <-requests
		want := fmt.Sprintf(`{stacklab_experiment=%q,stacklab_service="api"} |= "x\" |= \"y"`, e.Project)
		start, _ := strconv.ParseInt(q.Get("start"), 10, 64)
		end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
		if q.Get("query") != want || q.Get("direction") != "backward" || q.Get("limit") != "2" || end-start != int64(2*time.Minute) {
			t.Fatalf("unexpected Loki query %v", q)
		}
		var result struct {
			Entries []struct {
				Timestamp        time.Time
				Message          string
				Labels, Metadata map[string]string
			}
			Truncated bool
		}
		if err := json.Unmarshal(raw, &result); err != nil || !result.Truncated || len(result.Entries) != 1 {
			t.Fatalf("expected most recent match: %s (%v)", raw, err)
		}
		row := result.Entries[0]
		if row.Message != "second" || row.Timestamp.Unix() != 2 || row.Labels["stacklab_experiment"] != e.Project || row.Metadata["trace_id"] != "abc" {
			t.Fatalf("wrong log entry: %s", raw)
		}
	}
}

func TestLogsDefaultToTheLastFifteenMinutesAcrossServices(t *testing.T) {
	requests := make(chan url.Values, 1)
	dir, a, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Query()
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"streams","result":[]}}`)
	})
	raw := runCLI(t, dir, "logs", "a", "--json")
	q := <-requests
	start, _ := strconv.ParseInt(q.Get("start"), 10, 64)
	end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
	if q.Get("query") != fmt.Sprintf(`{stacklab_experiment=%q}`, a.Project) || end-start != int64(15*time.Minute) || q.Get("limit") != "101" {
		t.Fatalf("bad default query: %v", q)
	}
	if strings.TrimSpace(string(raw)) != `{"entries":[],"truncated":false}` {
		t.Fatalf("expected empty entries, got %s", raw)
	}
}

func TestLogsRejectInvalidOptionsAndMismatchedStreams(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"streams","result":[{"stream":{"stacklab_experiment":"another"},"values":[["123","secret"]]}]}}`)
	})
	for _, args := range [][]string{{"--since", "0s"}, {"--limit", "-1"}, {"--limit", "1001"}, {"api", "extra"}, {"--unknown"}} {
		if err := telemetryFailure(t, dir, append([]string{"logs", "a"}, args...)...); strings.Contains(err, "stream") {
			t.Errorf("sent invalid request %q", args)
		}
	}
	if err := telemetryFailure(t, dir, "logs", "a"); !strings.Contains(err, "stream") || strings.Contains(err, "secret") {
		t.Fatal(err)
	}
}
