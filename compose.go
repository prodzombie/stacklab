package stacklab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

type composeModel struct {
	Services map[string]object `json:"services"`
	Networks map[string]object `json:"networks,omitempty"`
	Volumes  map[string]object `json:"volumes,omitempty"`
	Secrets  map[string]object `json:"secrets,omitempty"`
	Configs  map[string]object `json:"configs,omitempty"`
}

func (e Experiment) compose(ctx context.Context, args ...string) ([]byte, error) {
	if len(args) > 0 && (args[0] == "up" || args[0] == "run") {
		if err := requireInputs(e.Required); err != nil {
			return nil, err
		}
	}
	base := []string{"compose", "-p", e.Project, "-f", "compose.json"}
	return run(ctx, e.Directory, "docker", append(base, args...)...)
}

func (e Experiment) up(ctx context.Context, args ...string) error {
	timeout := e.waitTimeout
	if timeout == 0 {
		timeout = defaultWaitTimeout
	}
	base := []string{"up", "--wait", "--wait-timeout", strconv.FormatInt(int64(timeout/time.Second), 10)}
	_, err := e.compose(ctx, append(base, args...)...)
	return err
}

func (e Experiment) prepare(ctx context.Context, dir string) error {
	c, err := readConfig(dir)
	if err != nil {
		return err
	}
	data, err := run(ctx, dir, "docker", "compose", "-p", e.Project, "-f", c.Compose, "config", "--format", "json")
	if err != nil {
		return err
	}
	var model composeModel
	if err := json.Unmarshal(data, &model); err != nil {
		return err
	}
	if err := model.checkIsolation(e.Project); err != nil {
		return err
	}
	built, err := model.builtImages(e.Project)
	if err != nil {
		return err
	}
	for name, s := range model.Services {
		delete(s, "container_name")
		for _, p := range entries(s, "ports") {
			delete(p, "published")
			p["host_ip"] = "127.0.0.1"
		}
		if build, ok := s["build"].(object); ok {
			build["context"], err = e.source(c, build["context"])
			if err != nil {
				return fmt.Errorf("build %s: %w", name, err)
			}
			s["image"] = experimentImage(e.Project, name)
			s["pull_policy"] = "never"
		} else if image, ok := built[taggedImage(s["image"])]; ok {
			s["image"] = image
			s["pull_policy"] = "never"
		}
		for _, v := range entries(s, "volumes") {
			if v["type"] == "bind" {
				if err := e.mount(c, v); err != nil {
					return fmt.Errorf("mount %s: %w", name, err)
				}
			}
		}
	}
	return replaceJSON(filepath.Join(e.Directory, "compose.json"), model)
}

func experimentImage(project, service string) string {
	return "localhost/" + project + "-" + service + ":dev"
}

func taggedImage(value any) string {
	image, _ := value.(string)
	if image == "" || strings.Contains(image, "@") || strings.Contains(path.Base(image), ":") {
		return image
	}
	return image + ":latest"
}

func (m composeModel) builtImages(project string) (map[string]string, error) {
	images, owners := map[string]string{}, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(m.Services)) {
		s := m.Services[name]
		image := taggedImage(s["image"])
		if _, ok := s["build"].(object); !ok || image == "" {
			continue
		}
		if owner, ok := owners[image]; ok {
			return nil, fmt.Errorf("services %s and %s both build image %q: give each its own image", owner, name, image)
		}
		owners[image] = name
		images[image] = experimentImage(project, name)
	}
	return images, nil
}

func entries(s object, key string) []object {
	values, _ := s[key].([]any)
	var result []object
	for _, v := range values {
		if item, ok := v.(object); ok {
			result = append(result, item)
		}
	}
	return result
}

var errOutside = errors.New("is outside the experiment repositories and shared directories")

func (e Experiment) mount(c config, v object) error {
	source, err := e.source(c, v["source"])
	if !errors.Is(err, errOutside) || len(e.Shared) == 0 {
		v["source"] = source
		return err
	}
	declared, _ := v["source"].(string)
	resolved, err := filepath.EvalSymlinks(declared)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(e.Shared, func(root string) bool { return within(root, resolved) }) {
		return fmt.Errorf("%q %w", declared, errOutside)
	}
	v["source"] = resolved
	v["read_only"] = true
	v["bind"] = object{"create_host_path": false}
	return nil
}

func (e Experiment) source(c config, value any) (string, error) {
	source, _ := value.(string)
	for repo, root := range c.Repositories {
		sub, err := filepath.Rel(root, source)
		if err == nil && filepath.IsLocal(sub) && e.Base.Revisions[repo] != "" {
			workspace := filepath.Join(e.Directory, repo)
			info, err := os.Lstat(workspace)
			if err != nil {
				return "", err
			}
			if !info.IsDir() {
				return "", fmt.Errorf("expected a workspace directory at %s", workspace)
			}
			confined, err := os.OpenRoot(workspace)
			if err != nil {
				return "", err
			}
			defer confined.Close()
			if _, err := confined.Stat(sub); err != nil {
				return "", fmt.Errorf("resolve %s inside workspace %s: %w", sub, repo, err)
			}
			return filepath.Join(workspace, sub), nil
		}
	}
	return "", fmt.Errorf("%q %w", source, errOutside)
}

func (m composeModel) checkIsolation(project string) error {
	for name, v := range m.Volumes {
		if v["external"] == true || v["name"] != project+"_"+name || v["driver_opts"] != nil || v["driver"] != nil && v["driver"] != "local" {
			return fmt.Errorf("volume %q must be local and scoped to the Compose project", name)
		}
	}
	for name, n := range m.Networks {
		if n["external"] == true || n["name"] != project+"_"+name || n["driver"] != nil && n["driver"] != "bridge" {
			return fmt.Errorf("network %q must belong to the Compose project", name)
		}
	}
	for name, s := range m.Services {
		if mode := s["network_mode"]; mode != nil && mode != "none" {
			return fmt.Errorf("service %s uses network_mode %v outside the project network", name, mode)
		}
		if s["volumes_from"] != nil {
			return fmt.Errorf("service %s inherits volumes from another container", name)
		}
		if build, ok := s["build"].(object); ok {
			if path, ok := build["dockerfile"].(string); ok && !filepath.IsLocal(path) {
				return fmt.Errorf("service %s has a dockerfile outside its build context", name)
			}
			if build["additional_contexts"] != nil || build["tags"] != nil {
				return fmt.Errorf("service %s has additional build contexts or tags shared between projects", name)
			}
		}
	}
	return nil
}
