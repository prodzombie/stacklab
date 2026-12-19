package stacklab

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReplayCanResolveComposeForCleanupWithoutTheRecipientsToken(t *testing.T) {
	t.Setenv("STACKLAB_JOB_TOKEN", "")
	dir := t.TempDir()
	m := manifest{Images: map[string]string{"job": strings.Repeat("a", 64)}, Compose: composeModel{Services: map[string]object{
		"job": {"environment": object{"TOKEN": "private"}},
	}}}
	if err := m.portableEnvironment(nil); err != nil {
		t.Fatal(err)
	}
	if err := saveNew(filepath.Join(dir, "compose.json"), m.Compose); err != nil {
		t.Fatal(err)
	}
	e := Experiment{Directory: dir, Project: "cleanup", Replay: true, Required: m.Required}
	if _, err := e.compose(t.Context(), "config", "--no-consistency", "--quiet"); err != nil {
		t.Fatalf("compose cleanup needs a secret: %v", err)
	}
	if _, err := e.compose(t.Context(), "run", "job"); err == nil || !strings.Contains(err.Error(), "STACKLAB_JOB_TOKEN") {
		t.Fatalf("missing check before running jobs: %v", err)
	}
	if err := m.configureReplay(e.Project); err == nil || !strings.Contains(err.Error(), "STACKLAB_JOB_TOKEN") {
		t.Fatalf("expected missing secret before startup, got %v", err)
	}
}
