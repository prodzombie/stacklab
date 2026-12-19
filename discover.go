package stacklab

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
)

type discovery struct {
	Services     []string `json:"services"`
	Metrics      []string `json:"metrics"`
	LogLabels    []string `json:"log_labels"`
	MetricLabels []string `json:"metric_labels"`
}

func (g grafana) discover(ctx context.Context, args []string) (discovery, error) {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	since := 15 * time.Minute
	fs.Func("since", "discovery window", positiveDuration(&since))
	if err := fs.Parse(args); err != nil {
		return discovery{}, err
	}
	if fs.NArg() != 0 {
		return discovery{}, errors.New("discover expects an experiment and optional --since")
	}
	if g.LokiUID == "" && g.PrometheusUID == "" {
		return discovery{}, errors.New("configure observability.loki_uid or observability.prometheus_uid in stacklab.yaml")
	}
	end := time.Now().UTC()
	selector := fmt.Sprintf(`{stacklab_experiment=%q}`, g.project)
	result := discovery{Services: []string{}, Metrics: []string{}, LogLabels: []string{}, MetricLabels: []string{}}
	for _, lookup := range []struct {
		uid, path, key string
		target         *[]string
	}{
		{g.LokiUID, "loki/api/v1/labels", "query", &result.LogLabels},
		{g.LokiUID, "loki/api/v1/label/stacklab_service/values", "query", &result.Services},
		{g.PrometheusUID, "api/v1/labels", "match[]", &result.MetricLabels},
		{g.PrometheusUID, "api/v1/label/__name__/values", "match[]", &result.Metrics},
		{g.PrometheusUID, "api/v1/label/stacklab_service/values", "match[]", &result.Services},
	} {
		if lookup.uid == "" {
			continue
		}
		q := url.Values{
			lookup.key: {selector},
			"start":    {end.Add(-since).Format(time.RFC3339Nano)},
			"end":      {end.Format(time.RFC3339Nano)},
		}
		var names []string
		if err := g.get(ctx, lookup.uid, lookup.path, q, &names); err != nil {
			return discovery{}, err
		}
		*lookup.target = append(*lookup.target, names...)
	}
	for _, names := range []*[]string{&result.Services, &result.Metrics, &result.LogLabels, &result.MetricLabels} {
		slices.Sort(*names)
		*names = slices.Compact(*names)
	}
	return result, nil
}

func (d discovery) text() string {
	return fmt.Sprintf("Services  %s\nMetrics  %s\nLog labels  %s\nMetric labels  %s",
		strings.Join(d.Services, ", "), strings.Join(d.Metrics, ", "), strings.Join(d.LogLabels, ", "), strings.Join(d.MetricLabels, ", "))
}
