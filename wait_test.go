package stacklab

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeDocker = `#!/bin/sh
echo "$*" >> "$FAKE_DOCKER/calls"
case "$*" in
  info*) echo '{"OSType":"linux","Architecture":"arm64","NCPU":1,"MemTotal":1}' ;;
  stats*) echo '{"Name":"job","CPUPerc":"0%","MemUsage":"1MiB"}' ;;
  *"config --format json") cat "$FAKE_DOCKER/model.json" ;;
  *"ps -q") echo abc ;;
  *"ps --all --format json") cat "$FAKE_DOCKER/ps.json" 2>/dev/null || true ;;
esac
`

func useFakeDocker(t *testing.T, model string) func() []string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(fakeDocker), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "model.json"), model)
	t.Setenv("FAKE_DOCKER", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "calls")); err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func waitTimeouts(calls []string) string {
	var waits []string
	for _, call := range calls {
		if _, after, ok := strings.Cut(call, "--wait-timeout "); ok {
			waits = append(waits, strings.Fields(after)[0])
		}
	}
	return strings.Join(waits, " ")
}

func TestWaitTimeoutMustBeAPositiveNumberOfWholeSeconds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stacklab.yaml")
	writeFile(t, path, "repositories: {api: api}\n")
	if c, err := readConfig(dir); err != nil || c.WaitTimeout != 2*time.Minute {
		t.Fatalf("expected the default, got %v, %v", c.WaitTimeout, err)
	}
	writeFile(t, path, "repositories: {api: api}\nwait_timeout: 20m\n")
	if c, err := readConfig(dir); err != nil || c.WaitTimeout != 20*time.Minute {
		t.Fatalf("expected 20m, got %v, %v", c.WaitTimeout, err)
	}
	for _, value := range []string{"0s", "-5s", "1500ms", "500ms"} {
		writeFile(t, path, "repositories: {api: api}\nwait_timeout: "+value+"\n")
		if _, err := readConfig(dir); err == nil || !strings.Contains(err.Error(), "wait_timeout") {
			t.Errorf("accepted %s: %v", value, err)
		}
	}
}

func TestEveryStartWaitsForTheConfiguredTimeout(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	config := `repositories: {api: api, worker: worker}
scenarios:
  noop: {service: job, command: ["true"], timeout: 10s}
`
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), config)
	a := createExperiment(t, dir, "a")
	createExperiment(t, dir, "b")
	calls := useFakeDocker(t, `{"services":{"api":{"build":{"context":"`+filepath.Join(dir, "api")+`"}}}}`)
	writeFile(t, filepath.Join(dir, "stacklab.yaml"), config+"wait_timeout: 20m\n")
	for _, tc := range []struct {
		args   []string
		starts int
	}{
		{[]string{"up", "a"}, 1},
		{[]string{"up", "b"}, 1},
		{[]string{"build", "a", "api"}, 1},
		{[]string{"compare", "a", "b", "--scenario", "noop"}, 22},
	} {
		runCLI(t, dir, tc.args...)
		if got := waitTimeouts(calls()); got != strings.TrimSpace(strings.Repeat("1200 ", tc.starts)) {
			t.Errorf("%v waited %q", tc.args, got)
		}
	}
	if err := os.Remove(filepath.Join(dir, "stacklab.yaml")); err != nil {
		t.Fatal(err)
	}
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	e.Replay = true
	if err := replaceJSON(filepath.Join(a, "experiment.json"), e); err != nil {
		t.Fatal(err)
	}
	runCLI(t, dir, "up", "a")
	if got := waitTimeouts(calls()); got != "120" {
		t.Errorf("replayed experiment waited %q", got)
	}
}
