package stacklab

import (
	"path/filepath"
	"strings"
	"testing"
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
