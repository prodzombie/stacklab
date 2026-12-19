package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"time"
)

type observability struct {
	GrafanaURL    string `yaml:"grafana_url"`
	LokiUID       string `yaml:"loki_uid"`
	PrometheusUID string `yaml:"prometheus_uid"`
}

func positiveDuration(target *time.Duration) func(string) error {
	return func(value string) error {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return errors.New("expected a positive duration such as 15m")
		}
		*target = d
		return nil
	}
}

type grafana struct {
	observability
	project string
	base    *url.URL
	token   string
}

func experimentGrafana(dir, name string) (grafana, error) {
	e, err := loadExperiment(dir, name)
	if err != nil {
		return grafana{}, err
	}
	c, err := loadConfig(dir)
	if err != nil {
		return grafana{}, err
	}
	base, err := url.Parse(c.Observability.GrafanaURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return grafana{}, errors.New("set observability.grafana_url to a Grafana HTTP(S) URL without credentials, query or fragment in stacklab.yaml")
	}
	token := os.Getenv("STACKLAB_GRAFANA_TOKEN")
	if token == "" {
		return grafana{}, errors.New("set STACKLAB_GRAFANA_TOKEN to a read-only Grafana service account token")
	}
	return grafana{observability: c.Observability, project: e.Project, base: base, token: token}, nil
}

var datasourceUID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (g grafana) get(ctx context.Context, uid, path string, query url.Values, data any) error {
	if !datasourceUID.MatchString(uid) {
		return errors.New("set a valid data source UID in stacklab.yaml under observability")
	}
	endpoint := g.base.JoinPath("api/datasources/proxy/uid", uid, path)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	client := http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("query Grafana: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Grafana data source %s returned HTTP %d (%s)", uid, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("read Grafana response: %w", err)
	}
	if len(body) > limit {
		return errors.New("Grafana response too large, narrow the query or time range")
	}
	envelope := struct {
		Status string
		Data   any
	}{Data: data}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Status != "success" || envelope.Data == nil {
		return fmt.Errorf("invalid or unsuccessful query response from Grafana data source %s", uid)
	}
	return nil
}
