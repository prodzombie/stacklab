package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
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
	Scenario      string   `json:"scenario"`
	Host          Host     `json:"host"`
	Running       []string `json:"running"`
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

// Host describes the resources available to the container engine.
type Host struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	CPUs         int    `json:"cpus"`
	Memory       int64  `json:"memory_bytes"`
}

func engine(ctx context.Context, dir string) (Host, error) {
	raw, err := run(ctx, dir, "docker", "info", "--format", "{{json .}}")
	if err != nil {
		return Host{}, err
	}
	var info struct {
		OSType, Architecture string
		NCPU                 int
		MemTotal             int64
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return Host{}, err
	}
	switch info.Architecture {
	case "aarch64":
		info.Architecture = "arm64"
	case "x86_64":
		info.Architecture = "amd64"
	}
	return Host{OS: info.OSType, Architecture: info.Architecture, CPUs: info.NCPU, Memory: info.MemTotal}, nil
}

func compare(ctx context.Context, dir, a, b, scenario string) (Comparison, error) {
	if a == b {
		return Comparison{}, errors.New("select two different experiments")
	}
	experiments := make(map[string]Experiment)
	for _, name := range slices.Sorted(slices.Values([]string{a, b})) {
		e, err := loadExperiment(dir, name)
		if err != nil {
			return Comparison{}, err
		}
		unlock, err := e.lock(ctx)
		if err != nil {
			return Comparison{}, err
		}
		defer unlock()
		if e.waitTimeout, err = waitTimeout(dir); err != nil {
			return Comparison{}, err
		}
		experiments[name] = e
	}
	s, ok := experiments[a].Scenarios[scenario]
	other := experiments[b].Scenarios[scenario]
	if !ok || s.Service != other.Service || !slices.Equal(s.Command, other.Command) || s.Timeout != other.Timeout || s.InPlace != other.InPlace {
		return Comparison{}, fmt.Errorf("both experiments must define the same scenario %q", scenario)
	}
	host, err := engine(ctx, dir)
	if err != nil {
		return Comparison{}, err
	}
	statuses, err := allStatus(ctx, dir)
	if err != nil {
		return Comparison{}, err
	}
	var running []string
	for _, status := range statuses {
		if slices.ContainsFunc(status.Services, func(s Service) bool { return s.State == "running" }) {
			running = append(running, status.Name)
		}
	}
	report, err := compareTrials(a, b, func(name string) (Measurement, error) {
		return experiments[name].trial(ctx, s)
	})
	if err != nil {
		return report, err
	}
	report.Host = host
	report.Running = running
	report.Scenario = scenario
	for _, e := range experiments {
		if err := replaceJSON(filepath.Join(e.Directory, "comparison.json"), report); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (c Comparison) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s/%s  %d CPUs  %.2f GiB  running: %s\n", c.Scenario, c.Host.OS, c.Host.Architecture, c.Host.CPUs, float64(c.Host.Memory)/(1<<30), strings.Join(c.Running, ", "))
	for _, v := range []Variant{c.A, c.B} {
		fmt.Fprintf(&b, "%s  %d runs  median %.3f ms  MAD %.3f ms\n", v.Name, len(v.Runs), v.Duration.Median, v.Duration.MAD)
		for _, name := range slices.Sorted(maps.Keys(v.Metrics)) {
			metric := v.Metrics[name]
			fmt.Fprintf(&b, "  %s  median %.3f  MAD %.3f\n", name, metric.Median, metric.MAD)
		}
	}
	if c.ChangePercent != nil {
		fmt.Fprintf(&b, "%s vs %s  %+.2f%%", c.B.Name, c.A.Name, *c.ChangePercent)
	}
	return strings.TrimSpace(b.String())
}
