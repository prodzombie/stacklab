package stacklab

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExamplesStartWithEqualButIndependentData(t *testing.T) {
	dir := setupExample(t)
	a := startExperiment(t, dir, "a")
	b := startExperiment(t, dir, "b")
	query := "SELECT sum(value) FROM jobs"
	if aSum, bSum := sql(t, a, query), sql(t, b, query); aSum != "5050" || bSum != aSum {
		t.Fatalf("expected the same seed, got %q and %q", aSum, bSum)
	}
	sql(t, a, "DELETE FROM jobs WHERE id=1")
	if aSum, bSum := sql(t, a, query), sql(t, b, query); aSum != "5049" || bSum != "5050" {
		t.Fatalf("after deleting from A got %q and %q", aSum, bSum)
	}
	runCLI(t, dir, "down", "a")
	runCLI(t, dir, "up", "a")
	if sum := sql(t, a, query); sum != "5050" {
		t.Fatalf("fresh start got %q", sum)
	}
}

func setupExample(t *testing.T) string {
	t.Helper()
	if !*dockerTests {
		t.Skip("use go test . -args -docker to start temporary containers")
	}
	dir := filepath.Join(t.TempDir(), "example")
	if _, err := run(t.Context(), ".", "sh", "example/init.sh", dir); err != nil {
		t.Fatal(err)
	}
	runCLI(t, dir, "snapshot", "baseline")
	return dir
}

func sql(t *testing.T, e Experiment, query string) string {
	t.Helper()
	raw, err := e.compose(t.Context(), "exec", "-T", "db", "psql", "-U", "postgres", "-Atc", query)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func TestRebuildingOneServiceLeavesOtherContainersAndDataUntouched(t *testing.T) {
	dir := setupExample(t)
	a := startExperiment(t, dir, "a")
	b := startExperiment(t, dir, "b")
	sql(t, a, "DELETE FROM jobs WHERE id=1")
	beforeDB := containerID(t, a, "db")
	beforeAPI := containerID(t, b, "api")
	writeFile(t, filepath.Join(a.Directory, "api", "query.go"), "package main\n\nconst query = \"SELECT sum(value) * 2 FROM jobs\"\n")
	runCLI(t, dir, "build", "a", "api", "--json")
	if got := get(t, endpoint(t, a, "api")); got != "10098" {
		t.Errorf("rebuilt API returned %s", got)
	}
	if got := get(t, endpoint(t, b, "api")); got != "5050" {
		t.Errorf("other experiment returned %s", got)
	}
	if beforeDB != containerID(t, a, "db") || beforeAPI != containerID(t, b, "api") {
		t.Fatal("unrelated container was replaced")
	}
}

func containerID(t *testing.T, e Experiment, service string) string {
	t.Helper()
	raw, err := e.compose(t.Context(), "ps", "-q", service)
	if err != nil || len(raw) == 0 {
		t.Fatalf("missing %s: %v", service, err)
	}
	return strings.TrimSpace(string(raw))
}

func endpoint(t *testing.T, e Experiment, name string) string {
	t.Helper()
	status, err := e.status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status.Services {
		if s.Service == name && len(s.Endpoints) > 0 {
			return s.Endpoints[0]
		}
	}
	t.Fatalf("no endpoint for %s in %+v", name, status)
	return ""
}

func get(t *testing.T, addr string) string {
	t.Helper()
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}
