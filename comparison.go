package stacklab

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// Distribution summarizes a sample by its median and median absolute deviation.
type Distribution struct {
	Median float64 `json:"median"`
	MAD    float64 `json:"mad"`
}

// Variant contains the measured runs of one experiment, excluding warmup.
type Variant struct {
	Name     string                  `json:"name"`
	Runs     []Measurement           `json:"runs"`
	Duration Distribution            `json:"duration_ms"`
	Metrics  map[string]Distribution `json:"metrics,omitempty"`
}

// Comparison expresses B's change in median command duration relative to A.
type Comparison struct {
	A             Variant  `json:"a"`
	B             Variant  `json:"b"`
	ChangePercent *float64 `json:"change_percent"`
}

func compareTrials(a, b string, run func(string) (Measurement, error)) (Comparison, error) {
	report := Comparison{A: Variant{Name: a}, B: Variant{Name: b}}
	pair := []*Variant{&report.A, &report.B}
	for round := 0; round <= 10; round++ {
		for _, v := range pair {
			m, err := run(v.Name)
			if err != nil {
				return report, fmt.Errorf("%s round %d: %w", v.Name, round, err)
			}
			if m.Error != "" || m.ExitCode != 0 {
				return report, fmt.Errorf("%s round %d exited %d: %s", v.Name, round, m.ExitCode, m.Error)
			}
			if round > 0 {
				v.Runs = append(v.Runs, m)
			}
		}
		if round > 0 {
			slices.Reverse(pair)
		}
	}
	report.A.summarize()
	report.B.summarize()
	if base := report.A.Duration.Median; base != 0 {
		change := (report.B.Duration.Median - base) * 100 / base
		report.ChangePercent = &change
	}
	return report, nil
}

func (v *Variant) summarize() {
	var durations []float64
	metrics := map[string][]float64{}
	for _, m := range v.Runs {
		durations = append(durations, float64(m.Duration)/float64(time.Millisecond))
		for key, value := range m.Metrics {
			metrics[key] = append(metrics[key], value)
		}
	}
	v.Duration = distribution(durations)
	v.Metrics = map[string]Distribution{}
	for key, values := range metrics {
		if len(values) == len(v.Runs) {
			v.Metrics[key] = distribution(values)
		}
	}
}

func distribution(values []float64) Distribution {
	median := func() float64 {
		slices.Sort(values)
		n := len(values)
		return (values[(n-1)/2] + values[n/2]) / 2
	}
	center := median()
	for i, x := range values {
		values[i] = math.Abs(x - center)
	}
	return Distribution{Median: center, MAD: median()}
}
