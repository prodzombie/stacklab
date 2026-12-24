package stacklab

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestServicesReusingABuiltImageRunTheExperimentsBuild(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  api:
    build: ./api
    image: example/app
  worker:
    image: example/app:latest
    pull_policy: always
  db:
    image: example/db
`)
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	model, err := e.freshModel()
	if err != nil {
		t.Fatal(err)
	}
	built := "localhost/" + e.Project + "-api:dev"
	if worker := model.Services["worker"]; worker["image"] != built || worker["pull_policy"] != "never" {
		t.Errorf("worker would run a host image: %+v", worker)
	}
	if db := model.Services["db"]; db["image"] != "example/db" {
		t.Errorf("rewrote an unrelated image: %+v", db)
	}
}

func TestTwoBuildsCannotClaimTheSameImage(t *testing.T) {
	dir := exampleRepositories(t)
	writeFile(t, filepath.Join(dir, "compose.yaml"), `services:
  worker:
    build: ./worker
    image: example/app:latest
  api:
    build: ./api
    image: example/app
`)
	runCLI(t, dir, "snapshot", "baseline")
	createExperiment(t, dir, "a")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.prepare(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "api and worker both build") {
		t.Fatalf("expected an ambiguous image error, got %v", err)
	}
}

func TestRebuildingAServiceRecreatesTheServicesSharingItsImage(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	a := createExperiment(t, dir, "a")
	writeFile(t, filepath.Join(a, "compose.json"), `{"services":{
		"api":{"build":{"context":"`+filepath.Join(a, "api")+`"},"image":"built"},
		"worker":{"image":"built"},
		"migrate":{"image":"built"},
		"db":{"image":"other"}}}`)
	calls := useFakeDocker(t, "")
	writeFile(t, filepath.Join(os.Getenv("FAKE_DOCKER"), "ps.json"), `{"Service":"worker","State":"running"}
{"Service":"migrate","State":"exited"}`)
	runCLI(t, dir, "build", "a", "api")
	var ups []string
	for _, call := range calls() {
		if _, args, ok := strings.Cut(call, " up "); ok {
			ups = append(ups, args)
		}
	}
	want := []string{
		"--wait --wait-timeout 120 --no-deps --no-build --force-recreate api worker",
		"--no-start --no-deps --no-build --force-recreate migrate",
	}
	if !slices.Equal(ups, want) {
		t.Fatalf("started %q", ups)
	}
}

func TestSharedImageSurvivesRebuildTrialAndExport(t *testing.T) {
	dir := dockerStack(t, `services:
  api:
    build: ./api
    image: example/shared-app
    command: ["sleep","300"]
  worker:
    image: example/shared-app
    command: ["sleep","300"]
  migrate:
    image: example/shared-app
    command: ["true"]
  web:
    image: alpine:3.21
    command: ["sleep","300"]
    depends_on:
      migrate: {condition: service_completed_successfully}
`)
	writeFile(t, filepath.Join(dir, "api", "Dockerfile"), "FROM alpine:3.21\nCOPY version /version\n")
	runCLI(t, dir, "snapshot", "source")
	runCLI(t, dir, "create", "a", "--from", "source")
	e, err := loadExperiment(dir, "a")
	if err != nil {
		t.Fatal(err)
	}
	cleanupStack(t, e)
	runCLI(t, dir, "up", "a")
	writeFile(t, filepath.Join(e.Directory, "api", "version"), "rebuilt")
	runCLI(t, dir, "build", "a", "api")
	if out, err := e.compose(t.Context(), "exec", "-T", "worker", "cat", "/version"); err != nil || string(out) != "rebuilt" {
		t.Fatalf("worker runs the old build: %q, %v", out, err)
	}
	m, err := e.trial(t.Context(), Scenario{Service: "worker", Command: []string{"cat", "/version"}, Timeout: 15 * time.Second})
	if err != nil || m.Output != "rebuilt" {
		t.Fatalf("trial runs another image: %+v, %v", m, err)
	}
	manifest, err := e.manifest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{"worker", "migrate"} {
		if manifest.Images[service] != manifest.Images["api"] {
			t.Errorf("export would ship another image for %s: %v", service, manifest.Images)
		}
	}
}
