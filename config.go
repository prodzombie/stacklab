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
	for name, s := range c.Scenarios {
		if err := s.check(); err != nil {
			return c, fmt.Errorf("scenario %s: %w", name, err)
		}
	}
	return c, nil
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
