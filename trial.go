package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ResourceSample records Docker's CPU and memory readings for one service container.
type ResourceSample struct {
	Container string `json:"container"`
	CPU       string `json:"cpu"`
	Memory    string `json:"memory"`
}

func (e Experiment) freshModel() (composeModel, error) {
	var m composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &m); err != nil {
		return m, err
	}
	if err := m.checkIsolation(e.Project); err != nil {
		return m, err
	}
	for _, v := range m.Volumes {
		delete(v, "name")
	}
	for _, n := range m.Networks {
		delete(n, "name")
	}
	for name, s := range m.Services {
		for _, v := range entries(s, "volumes") {
			if v["type"] == "bind" {
				return m, fmt.Errorf("service %s uses a host mount: include its files in the image for a reproducible trial", name)
			}
		}
		delete(s, "build")
		s["pull_policy"] = "never"
	}
	return m, nil
}

func (e Experiment) trial(ctx context.Context, s Scenario) (m Measurement, err error) {
	model, err := e.freshModel()
	if err != nil {
		return m, err
	}
	dir, err := os.MkdirTemp(e.Directory, "trial-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(dir)
	tmp := Experiment{Directory: dir, Project: e.Project + "-" + filepath.Base(dir)}
	if err := saveNew(filepath.Join(dir, "compose.json"), model); err != nil {
		return m, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_, downErr := tmp.compose(cleanup, "down", "--volumes", "--remove-orphans", "-t", "1")
		err = errors.Join(err, downErr)
	}()
	if _, err := tmp.compose(ctx, "up", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "120"); err != nil {
		return m, err
	}
	containers, err := tmp.compose(ctx, "ps", "-q")
	if err != nil {
		return m, err
	}
	ids := strings.Fields(string(containers))
	if len(ids) == 0 {
		return m, errors.New("no running containers to measure")
	}
	sample := make(chan error, 1)
	var resources []ResourceSample
	go func() {
		var sampleErr error
		resources, sampleErr = tmp.sample(ctx, ids)
		sample <- sampleErr
	}()
	m = tmp.execute(ctx, s)
	err = <-sample
	m.Resources = resources
	return m, err
}

func (e Experiment) sample(ctx context.Context, ids []string) ([]ResourceSample, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := append([]string{"stats", "--no-stream", "--format", "json"}, ids...)
	data, err := run(ctx, e.Directory, "docker", args...)
	if err != nil {
		return nil, err
	}
	var samples []ResourceSample
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var row struct{ Name, CPUPerc, MemUsage string }
		if err := dec.Decode(&row); err != nil {
			return nil, err
		}
		samples = append(samples, ResourceSample{Container: row.Name, CPU: row.CPUPerc, Memory: row.MemUsage})
	}
	if len(samples) == 0 {
		return nil, errors.New("docker stats returned no data")
	}
	return samples, nil
}
