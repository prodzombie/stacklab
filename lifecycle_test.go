package stacklab

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var dockerTests = flag.Bool("docker", false, "run integration tests against the local Docker engine")

func TestThreeExperimentsListenOnDifferentLoopbackPorts(t *testing.T) {
	dir := dockerStack(t, `services:
  cache:
    image: redis:7.4-alpine
    container_name: shared
    ports: ["6379:6379"]
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 1s
      timeout: 2s
      retries: 10
`)
	addresses := map[string]bool{}
	for _, name := range []string{"a", "b", "bug"} {
		startExperiment(t, dir, name)
	}
	raw := runCLI(t, dir, "status", "--json")
	var status []struct {
		Name     string
		Services []struct {
			Service   string
			State     string
			Endpoints []string
		}
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	for _, e := range status {
		if len(e.Services) != 1 || e.Services[0].State != "running" || len(e.Services[0].Endpoints) != 1 {
			t.Fatalf("bad status: %s", raw)
		}
		addr := e.Services[0].Endpoints[0]
		if !strings.HasPrefix(addr, "127.0.0.1:") || addresses[addr] {
			t.Fatalf("bad mapping for %s: %s", e.Name, raw)
		}
		addresses[addr] = true
		if got := pingRedis(t, addr); got != "+PONG" {
			t.Errorf("%s returned %q", addr, got)
		}
	}
	if len(addresses) != 3 {
		t.Fatalf("want three live stacks, got %s", raw)
	}
}

func TestFailedFirstStartRollsBackContainersAndCanBeRetried(t *testing.T) {
	dir := dockerStack(t, `services:
  job:
    image: alpine:3.21
    command: ["sh","-c","exit 42"]
    healthcheck:
      test: ["CMD", "false"]
      interval: 1s
      retries: 2
    volumes: ["jobs:/jobs"]
volumes:
  jobs:
`)
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, e)
	err = (CLI{Directory: dir}).Run(t.Context(), "up", "a")
	if err == nil {
		t.Fatal("broken job reported success")
	}
	if ids, err := e.compose(t.Context(), "ps", "-aq"); err != nil || len(ids) != 0 {
		t.Fatalf("left a failed container behind: %q, %v", ids, err)
	}
	if _, err := run(t.Context(), dir, "docker", "volume", "inspect", e.Project+"_jobs"); err == nil {
		t.Fatal("partially seeded volume survived")
	}
	writeFile(t, filepath.Join(dir, "compose.yaml"), trialStack)
	runCLI(t, dir, "up", "a")
	containerID(t, e, "job")
}

func dockerStack(t *testing.T, compose string) string {
	t.Helper()
	if !*dockerTests {
		t.Skip("use go test . -args -docker to start temporary containers")
	}
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "compose.yaml"), compose)
	runCLI(t, dir, "snapshot", "baseline")
	return dir
}

func startExperiment(t *testing.T, dir, name string) Experiment {
	t.Helper()
	createExperiment(t, dir, name)
	e, err := loadExperiment(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, e)
	runCLI(t, dir, "up", name)
	return e
}

func cleanupStack(t *testing.T, e Experiment) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(e.Directory, "compose.json")); os.IsNotExist(err) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := e.compose(ctx, "down", "--volumes", "--remove-orphans", "-t", "1"); err != nil {
			t.Error(err)
		}
		var model composeModel
		if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
			t.Error(err)
			return
		}
		for _, service := range model.Services {
			image, _ := service["image"].(string)
			if strings.HasPrefix(image, "localhost/"+e.Project+"-") {
				run(ctx, e.Directory, "docker", "image", "rm", image)
			}
		}
	})
}

func pingRedis(t *testing.T, addr string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, "PING\r\n"); err != nil {
		t.Fatal(err)
	}
	result, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(result)
}

func TestDownPreservesEditsAndOtherRunningExperiments(t *testing.T) {
	dir := dockerStack(t, `services:
  cache:
    image: redis:7.4-alpine
    ports: ["6379"]
    volumes: ["cache:/data"]
volumes:
  cache:
`)
	a := startExperiment(t, dir, "a")
	b := startExperiment(t, dir, "b")
	file := filepath.Join(a.Directory, "api", "version")
	writeFile(t, file, "unfinished")
	runCLI(t, dir, "down", "a", "--json")
	runCLI(t, dir, "down", "a")
	version, err := os.ReadFile(file)
	if err != nil || string(version) != "unfinished" {
		t.Fatalf("edits lost: %q, %v", version, err)
	}
	stopped, err := a.status(t.Context())
	if err != nil || len(stopped.Services) != 0 {
		t.Fatalf("A still active: %+v, %v", stopped, err)
	}
	if _, err := run(t.Context(), dir, "docker", "volume", "inspect", a.Project+"_cache"); err == nil {
		t.Fatal("temporary volume still exists")
	}
	status, err := b.status(t.Context())
	if err != nil || len(status.Services) != 1 || pingRedis(t, status.Services[0].Endpoints[0]) != "+PONG" {
		t.Fatalf("B interrupted: %+v, %v", status, err)
	}
}
