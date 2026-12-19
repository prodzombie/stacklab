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
)

// Status lists the services and host endpoints of one experiment.
type Status struct {
	Name      string    `json:"name"`
	Project   string    `json:"project"`
	Directory string    `json:"directory"`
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

func (e Experiment) up(ctx context.Context) error {
	_, err := e.compose(ctx, "up", "--build", "--wait", "--wait-timeout", "120")
	return err
}

func (e Experiment) rebuild(ctx context.Context, service string) error {
	var model composeModel
	if err := readJSON(filepath.Join(e.Directory, "compose.json"), &model); err != nil {
		return err
	}
	if model.Services[service]["build"] == nil {
		return fmt.Errorf("service %q has no build context in %s", service, e.Name)
	}
	if _, err := e.compose(ctx, "build", service); err != nil {
		return err
	}
	_, err := e.compose(ctx, "up", "--no-deps", "--no-build", "--force-recreate", "--wait", "--wait-timeout", "120", service)
	return err
}

func (e Experiment) status(ctx context.Context) (Status, error) {
	status := Status{Name: e.Name, Project: e.Project, Directory: e.Directory, Services: []Service{}}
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
