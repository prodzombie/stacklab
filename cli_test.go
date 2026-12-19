package stacklab

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCommandHelpAndFailureUseTheSelectedOutputFormat(t *testing.T) {
	dir := t.TempDir()
	plain := string(runCLI(t, dir, "--help"))
	var help struct{ Commands []string }
	raw := runCLI(t, dir, "--help", "--json")
	if err := json.Unmarshal(raw, &help); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"snapshot", "create", "up", "status", "discover", "logs", "metrics", "build", "run", "compare", "export", "replay", "down"} {
		if !strings.Contains(plain, command) || !strings.Contains(strings.Join(help.Commands, " "), command) {
			t.Errorf("missing help for %s", command)
		}
	}
	var out bytes.Buffer
	err := (CLI{Directory: dir, Stdout: &out}).Run(t.Context(), "up", "missing", "--json")
	if err == nil {
		t.Fatal("expected failure")
	}
	var failure struct{ Error string }
	if json.Unmarshal(out.Bytes(), &failure) != nil || !strings.Contains(failure.Error, "missing") {
		t.Fatalf("expected JSON error, got %s", out.Bytes())
	}
}
