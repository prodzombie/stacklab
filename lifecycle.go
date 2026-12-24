package stacklab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Status lists the services and host endpoints of one experiment.
type Status struct {
	Name      string    `json:"name"`
	Project   string    `json:"project"`
	Directory string    `json:"directory"`
	Shared    []string  `json:"shared,omitempty"`
	Services  []Service `json:"services"`
}

// Service describes a container and the local addresses exposed by Docker.
type Service struct {
	Service   string   `json:"service"`
	State     string   `json:"state"`
	Endpoints []string `json:"endpoints"`
}

func (s Status) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s", s.Name, s.Project, s.Directory)
	for _, v := range s.Services {
		fmt.Fprintf(&b, "\n  %s  %s  %s", v.Service, v.State, strings.Join(v.Endpoints, " "))
	}
	return b.String()
}

func (e Experiment) status(ctx context.Context) (Status, error) {
	status := Status{Name: e.Name, Project: e.Project, Directory: e.Directory, Shared: e.Shared, Services: []Service{}}
	if _, err := os.Stat(filepath.Join(e.Directory, "compose.json")); errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	raw, err := e.compose(ctx, "ps", "--all", "--format", "json")
	if err != nil {
		return status, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var item struct {
			Service, State string
			Publishers     []struct {
				URL           string
				PublishedPort int
			}
		}
		if err := dec.Decode(&item); err == io.EOF {
			break
		} else if err != nil {
			return status, err
		}
		service := Service{Service: item.Service, State: item.State, Endpoints: []string{}}
		for _, p := range item.Publishers {
			if p.PublishedPort != 0 {
				service.Endpoints = append(service.Endpoints, fmt.Sprintf("%s:%d", p.URL, p.PublishedPort))
			}
		}
		status.Services = append(status.Services, service)
	}
	return status, nil
}

func allStatus(ctx context.Context, dir string) ([]Status, error) {
	result := []Status{}
	entries, err := os.ReadDir(filepath.Join(dir, ".stacklab", "experiments"))
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		e, err := loadExperiment(dir, entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s, err := e.status(ctx)
		if err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, nil
}

func (e Experiment) down(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(e.Directory, "compose.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	_, err := e.compose(ctx, "down", "--volumes", "--remove-orphans")
	return err
}

func (e Experiment) startWorkspaces(ctx context.Context, dir string) error {
	previous, err := e.status(ctx)
	if err != nil {
		return err
	}
	path := filepath.Join(e.Directory, "compose.json")
	var last json.RawMessage
	if len(previous.Services) > 0 {
		if err := readJSON(path, &last); err != nil {
			return err
		}
	}
	if err := e.prepare(ctx, dir); err != nil {
		return err
	}
	err = e.build(ctx, "")
	if err != nil && len(last) > 0 {
		return errors.Join(err, replaceJSON(path, last))
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		return errors.Join(err, e.down(cleanup))
	}
	return err
}
