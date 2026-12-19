package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

func scopedPromQL(project, query string) (string, error) {
	expr, err := parser.ParseExpr(query)
	if err != nil {
		return "", fmt.Errorf("invalid PromQL: %w", err)
	}
	scope := labels.MustNewMatcher(labels.MatchEqual, "stacklab_experiment", project)
	var selected, conflict bool
	parser.Inspect(expr, func(n parser.Node, _ []parser.Node) error {
		selector, ok := n.(*parser.VectorSelector)
		if !ok {
			return nil
		}
		selected = true
		present := false
		for _, matcher := range selector.LabelMatchers {
			if matcher.Name != scope.Name {
				continue
			}
			present = true
			if matcher.Type != scope.Type || matcher.Value != project {
				conflict = true
			}
		}
		if !present {
			selector.LabelMatchers = append(selector.LabelMatchers, scope)
		}
		return nil
	})
	if !selected || conflict {
		return "", errors.New("PromQL must select metrics from this experiment only, omit the stacklab_experiment matcher")
	}
	return expr.String(), nil
}

type metricResult struct {
	ResultType string            `json:"resultType"`
	Result     []json.RawMessage `json:"result"`
	Truncated  bool              `json:"truncated"`
}

func (g grafana) metrics(ctx context.Context, query string, args []string) (metricResult, error) {
	fs := flag.NewFlagSet("metrics", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var since, step time.Duration
	fs.Func("since", "range duration", positiveDuration(&since))
	fs.Func("step", "sample interval", positiveDuration(&step))
	limit := fs.Int("limit", 100, "maximum series")
	if err := fs.Parse(args); err != nil {
		return metricResult{}, err
	}
	if fs.NArg() != 0 || *limit < 1 || *limit > 1000 {
		return metricResult{}, errors.New("metrics expects a PromQL expression and --limit between 1 and 1000")
	}
	scoped, err := scopedPromQL(g.project, query)
	if err != nil {
		return metricResult{}, err
	}
	path := "api/v1/query"
	q := url.Values{"query": {scoped}, "limit": {strconv.Itoa(*limit + 1)}}
	if since > 0 || step > 0 {
		if step == 0 {
			step = max(15*time.Second, (since / 240).Round(time.Second))
		}
		if since == 0 || step < time.Millisecond || since/step >= 1000 {
			return metricResult{}, errors.New("range queries require a positive --since and a --step of at least 1ms with at most 1000 samples per series")
		}
		path = "api/v1/query_range"
		end := time.Now().UTC()
		q.Set("start", end.Add(-since).Format(time.RFC3339Nano))
		q.Set("end", end.Format(time.RFC3339Nano))
		q.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
	}
	var result metricResult
	if err := g.get(ctx, g.PrometheusUID, path, q, &result); err != nil {
		return metricResult{}, err
	}
	switch result.ResultType {
	case "vector", "matrix":
		if len(result.Result) > *limit {
			result.Result = result.Result[:*limit]
			result.Truncated = true
		}
	case "scalar", "string":
		if len(result.Result) != 2 {
			return metricResult{}, errors.New("invalid Prometheus sample")
		}
	default:
		return metricResult{}, errors.New("unknown Prometheus result type")
	}
	return result, nil
}

func (r metricResult) text() string {
	if r.ResultType == "scalar" || r.ResultType == "string" {
		return string(r.Result[1])
	}
	var b strings.Builder
	for _, row := range r.Result {
		var series struct {
			Metric                               map[string]string
			Value, Values, Histogram, Histograms json.RawMessage
		}
		if json.Unmarshal(row, &series) != nil {
			fmt.Fprintln(&b, string(row))
			continue
		}
		name := series.Metric[labels.MetricName]
		delete(series.Metric, labels.MetricName)
		b.WriteString(name + labels.FromMap(series.Metric).String())
		for _, samples := range []json.RawMessage{series.Value, series.Values, series.Histogram, series.Histograms} {
			if samples != nil {
				fmt.Fprintf(&b, "  %s", samples)
			}
		}
		b.WriteByte('\n')
	}
	if r.Truncated {
		b.WriteString("More series available\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}
