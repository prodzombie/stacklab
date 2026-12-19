package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func telemetryFixture(t *testing.T, handler http.HandlerFunc) (string, Experiment, Experiment) {
	t.Helper()
	dir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer local-test-token" {
			t.Errorf("expected an authenticated GET to %s", r.URL.Path)
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("STACKLAB_GRAFANA_TOKEN", "local-test-token")
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), `repositories: {api: api}
observability:
  grafana_url: `+server.URL+`/grafana/
  loki_uid: logs-1
  prometheus_uid: mimir-1
`)
	create := func(name string) Experiment {
		e, err := experimentAt(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := saveNew(filepath.Join(e.Directory, "experiment.json"), e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	return dir, create("a"), create("b")
}

func telemetryFailure(t *testing.T, dir string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	err := (CLI{Directory: dir, Stdout: &out}).Run(t.Context(), append(args, "--json")...)
	var result struct{ Error string }
	if err == nil || json.Unmarshal(out.Bytes(), &result) != nil || result.Error != err.Error() || strings.Contains(out.String(), "local-test-token") {
		t.Fatalf("expected a safe JSON error, got %s (%v)", out.Bytes(), err)
	}
	return result.Error
}

func TestGrafanaErrorsDoNotDiscloseCredentials(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.RawQuery, "redirect"):
			http.Redirect(w, r, "/unsafe", http.StatusFound)
		case r.URL.Path == "/unsafe":
			t.Error("followed a redirect")
		default:
			http.Error(w, r.Header.Get("Authorization"), http.StatusForbidden)
		}
	})
	if err := telemetryFailure(t, dir, "logs", "a"); !strings.Contains(err, "403") {
		t.Fatal(err)
	}
	if err := telemetryFailure(t, dir, "logs", "a", "--search", "redirect"); !strings.Contains(err, "302") {
		t.Fatal(err)
	}
	t.Setenv("STACKLAB_GRAFANA_TOKEN", "")
	if err := telemetryFailure(t, dir, "logs", "a"); !strings.Contains(err, "STACKLAB_GRAFANA_TOKEN") {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), "repositories: {api: api}\n")
	if err := telemetryFailure(t, dir, "logs", "a"); !strings.Contains(err, "observability") {
		t.Fatal(err)
	}
}

func TestGrafanaRequestsRespectCancellationAndResponseBounds(t *testing.T) {
	dir, _, _ := telemetryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "wait") {
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, strings.Repeat(" ", 9<<20))
	})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := (CLI{Directory: dir}).Run(ctx, "logs", "a", "--search", "wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	if err := telemetryFailure(t, dir, "logs", "a"); !strings.Contains(err, "too large") {
		t.Fatal(err)
	}
}
