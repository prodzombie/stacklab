package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type logEntry struct {
	Timestamp time.Time         `json:"timestamp"`
	Labels    map[string]string `json:"labels"`
	Message   string            `json:"message"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

type logResult struct {
	Entries   []logEntry `json:"entries"`
	Truncated bool       `json:"truncated"`
}

type lokiStreams struct {
	ResultType string
	Result     []struct {
		Stream map[string]string
		Values [][]json.RawMessage
	}
}

func (g grafana) logs(ctx context.Context, args []string) (logResult, error) {
	var service string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		service, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	search := fs.String("search", "", "literal text")
	since := 15 * time.Minute
	fs.Func("since", "log window", positiveDuration(&since))
	limit := fs.Int("limit", 100, "maximum entries")
	if err := fs.Parse(args); err != nil {
		return logResult{}, err
	}
	if fs.NArg() != 0 || *limit < 1 || *limit > 1000 {
		return logResult{}, errors.New("logs expects an optional service, positive --since and --limit between 1 and 1000")
	}
	selector := fmt.Sprintf(`{stacklab_experiment=%q`, g.project)
	if service != "" {
		selector += fmt.Sprintf(`,stacklab_service=%q`, service)
	}
	selector += "}"
	if *search != "" {
		selector += " |= " + strconv.Quote(*search)
	}
	end := time.Now()
	q := url.Values{
		"query":     {selector},
		"direction": {"backward"},
		"limit":     {strconv.Itoa(*limit + 1)},
		"start":     {strconv.FormatInt(end.Add(-since).UnixNano(), 10)},
		"end":       {strconv.FormatInt(end.UnixNano(), 10)},
	}
	var data lokiStreams
	if err := g.get(ctx, g.LokiUID, "loki/api/v1/query_range", q, &data); err != nil {
		return logResult{}, err
	}
	return data.entries(g.project, service, *limit)
}

func (data lokiStreams) entries(project, service string, limit int) (logResult, error) {
	if data.ResultType != "streams" {
		return logResult{}, errors.New("expected Loki streams")
	}
	result := logResult{Entries: []logEntry{}}
	for _, s := range data.Result {
		if s.Stream["stacklab_experiment"] != project || service != "" && s.Stream["stacklab_service"] != service {
			return logResult{}, errors.New("Loki returned a stream outside the requested experiment or service")
		}
		for _, v := range s.Values {
			entry := logEntry{Labels: s.Stream}
			var nanos string
			if len(v) < 2 || json.Unmarshal(v[0], &nanos) != nil || json.Unmarshal(v[1], &entry.Message) != nil ||
				len(v) > 2 && json.Unmarshal(v[2], &entry.Metadata) != nil {
				return logResult{}, errors.New("invalid Loki log entry")
			}
			ns, err := strconv.ParseInt(nanos, 10, 64)
			if err != nil {
				return logResult{}, errors.New("invalid Loki timestamp")
			}
			entry.Timestamp = time.Unix(0, ns).UTC()
			result.Entries = append(result.Entries, entry)
		}
	}
	slices.SortStableFunc(result.Entries, func(a, b logEntry) int { return b.Timestamp.Compare(a.Timestamp) })
	if len(result.Entries) > limit {
		result.Truncated = true
		result.Entries = result.Entries[:limit]
	}
	return result, nil
}

func (r logResult) text() string {
	var b strings.Builder
	for _, entry := range r.Entries {
		fmt.Fprintf(&b, "%s  %s  %s\n", entry.Timestamp.Format(time.RFC3339Nano), entry.Labels["stacklab_service"], entry.Message)
	}
	if r.Truncated {
		b.WriteString("More matches available\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}
