package stacklab

import (
	"strings"
	"testing"
	"time"
)

func TestComparisonAlternatesTheLoadAndExcludesWarmupAndOutliersFromTheMedian(t *testing.T) {
	var order []string
	report, err := compareTrials("a", "b", func(name string) (Measurement, error) {
		order = append(order, name)
		d := 100 * time.Millisecond
		if name == "b" {
			d = 150 * time.Millisecond
		}
		if len(order) <= 3 {
			d = 10 * time.Second
		}
		return Measurement{Duration: d, Metrics: map[string]float64{"latency": float64(d.Milliseconds())}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(order, ""); got != "ab"+strings.Repeat("abba", 5) {
		t.Fatalf("expected warmup then alternating pairs, got %q", got)
	}
	if len(report.A.Runs) != 10 || len(report.B.Runs) != 10 {
		t.Fatal("expected ten measurements per variant")
	}
	if report.A.Duration.Median != 100 || report.B.Duration.Median != 150 || report.A.Duration.MAD != 0 || report.A.Metrics["latency"].Median != 100 {
		t.Fatalf("bad summary: %+v", report)
	}
	if report.ChangePercent == nil || *report.ChangePercent != 50 {
		t.Fatalf("want 50%% slower, got %+v", report)
	}
}
