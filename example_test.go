package stacklab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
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

func TestParallelExampleScenariosReachTheirOwnDatabase(t *testing.T) {
	dir := setupExample(t)
	names := []string{"feature-a", "feature-b", "bug-123"}
	for _, name := range names {
		createExperiment(t, dir, name)
		e, err := loadExperiment(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		cleanupStack(t, e)
	}
	parallel := func(action func(int, string) error) {
		t.Helper()
		var group sync.WaitGroup
		for i, name := range names {
			group.Go(func() {
				if err := action(i, name); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			})
		}
		group.Wait()
		if t.Failed() {
			t.FailNow()
		}
	}
	parallel(func(_ int, name string) error {
		return (CLI{Directory: dir}).Run(t.Context(), "up", name)
	})
	for i, name := range names {
		e, err := loadExperiment(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		if rows := sql(t, e, "SELECT seq_tup_read FROM pg_stat_user_tables WHERE relname='jobs'"); rows != "0" {
			t.Fatalf("health checks read %s rows before the first scenario", rows)
		}
		sql(t, e, fmt.Sprintf("UPDATE jobs SET value=value+%d WHERE id=1", i))
	}
	for range 4 {
		parallel(func(i int, name string) error {
			var out bytes.Buffer
			if err := (CLI{Directory: dir, Stdout: &out}).Run(t.Context(), "run", name, "--scenario", "processing", "--json"); err != nil {
				return err
			}
			var result Measurement
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				return err
			}
			if result.Metrics["total"] != float64(5050+i) {
				return fmt.Errorf("wrong database: %+v", result)
			}
			t.Logf("%s total %.0f latency %.2fms", name, result.Metrics["total"], result.Metrics["latency_ms"])
			return nil
		})
	}
}
