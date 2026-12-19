package stacklab

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const trialStack = `services:
  job:
    image: alpine:3.21
    command: ["sleep","300"]
    volumes: ["jobs:/jobs"]
volumes:
  jobs:
`

func TestTrialStartsFreshAndLeavesExistingDataUntouched(t *testing.T) {
	dir := dockerStack(t, trialStack)
	a := startExperiment(t, dir, "a")
	original := containerID(t, a, "job")
	_, err := a.compose(t.Context(), "exec", "-T", "job", "touch", "/jobs/used")
	if err != nil {
		t.Fatal(err)
	}
	s := Scenario{Service: "job", Command: []string{"sh", "-c", `test ! -e /jobs/used && touch /jobs/used && echo '{"jobs":1}'`}, Timeout: 15 * time.Second}
	for range 2 {
		m, err := a.trial(t.Context(), s)
		if err != nil || m.Metrics["jobs"] != 1 || len(m.Resources) == 0 {
			t.Fatalf("missing seed reset or stats: %+v, %v", m, err)
		}
	}
	if containerID(t, a, "job") != original {
		t.Fatal("the live service was restarted")
	}
	if _, err := a.compose(t.Context(), "exec", "-T", "job", "test", "-e", "/jobs/used"); err != nil {
		t.Fatal("the live volume was reset")
	}
	matches, err := filepath.Glob(filepath.Join(a.Directory, "trial-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("found temporary project directories: %s (%v)", strings.Join(matches, ", "), err)
	}
}
