package stacklab

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOnlyChangesToTheSameExperimentWaitForTheLock(t *testing.T) {
	dir := exampleRepositories(t)
	runCLI(t, dir, "snapshot", "baseline")
	a, _ := experimentAt(dir, "a")
	release, err := a.lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	createExperiment(t, dir, "b")

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = (CLI{Directory: dir}).Run(ctx, "create", "a", "--from", "baseline")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent edit returned %v, want the lock wait to time out", err)
	}
	release()
	createExperiment(t, dir, "a")
}
