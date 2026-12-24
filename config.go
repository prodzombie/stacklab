package stacklab

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"go.yaml.in/yaml/v3"
)

type config struct {
	Observability     observability       `yaml:"observability"`
	PublicEnvironment []string            `yaml:"public_environment"`
	Repositories      map[string]string   `yaml:"repositories"`
	Compose           string              `yaml:"compose"`
	Shared            []string            `yaml:"shared"`
	Scenarios         map[string]Scenario `yaml:"scenarios"`
	WaitTimeout       time.Duration       `yaml:"wait_timeout"`
}

const defaultWaitTimeout = 2 * time.Minute

func loadConfig(dir string) (config, error) {
	c := config{WaitTimeout: defaultWaitTimeout}
	f, err := os.Open(filepath.Join(dir, "stacklab.yaml"))
	if err != nil {
		return c, err
	}
	defer f.Close()
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil {
		return c, fmt.Errorf("stacklab.yaml: %w", err)
	}
	if c.WaitTimeout <= 0 || c.WaitTimeout%time.Second != 0 {
		return c, errors.New("stacklab.yaml: wait_timeout must be a positive number of whole seconds")
	}
	return c, nil
}

func waitTimeout(dir string) (time.Duration, error) {
	c, err := loadConfig(dir)
	if errors.Is(err, os.ErrNotExist) {
		return defaultWaitTimeout, nil
	}
	return c.WaitTimeout, err
}

func readConfig(dir string) (config, error) {
	c, err := loadConfig(dir)
	if err != nil {
		return c, err
	}
	if len(c.Repositories) == 0 {
		return c, errors.New("stacklab.yaml: missing repositories")
	}
	if c.Compose == "" {
		c.Compose = "compose.yaml"
	}
	if !filepath.IsAbs(c.Compose) {
		c.Compose = filepath.Join(dir, c.Compose)
	}
	for repo, path := range c.Repositories {
		if !validName.MatchString(repo) || path == "" {
			return c, fmt.Errorf("invalid repository %q", repo)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		c.Repositories[repo] = filepath.Clean(path)
	}
	for i, path := range c.Shared {
		if c.Shared[i], err = sharedDirectory(dir, path, c.Repositories); err != nil {
			return c, fmt.Errorf("stacklab.yaml: %w", err)
		}
	}
	for name, s := range c.Scenarios {
		if err := s.check(); err != nil {
			return c, fmt.Errorf("scenario %s: %w", name, err)
		}
	}
	return c, nil
}

func sharedDirectory(dir, path string, repositories map[string]string) (string, error) {
	if path == "" {
		return "", errors.New("empty shared directory")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("shared directory %s: %w", path, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("shared directory %s: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("shared directory %s is not a directory", path)
	}
	for repo, root := range repositories {
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
		if within(root, resolved) || within(resolved, root) {
			return "", fmt.Errorf("shared directory %s overlaps repository %s", path, repo)
		}
	}
	return resolved, nil
}

func within(root, path string) bool {
	sub, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(sub)
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
