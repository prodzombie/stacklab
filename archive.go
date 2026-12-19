package stacklab

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Archive lists the file and inputs a recipient needs for replay.
type Archive struct {
	Path     string   `json:"path"`
	Platform string   `json:"platform"`
	Required []string `json:"required_environment"`
}

type savedRun struct {
	Scenario string      `json:"scenario"`
	Result   Measurement `json:"result"`
}

type manifest struct {
	Version    int                    `json:"version"`
	Name       string                 `json:"name"`
	Platform   string                 `json:"platform"`
	Required   []string               `json:"required_environment"`
	Base       Snapshot               `json:"base"`
	Sources    map[string]BuildSource `json:"builds"`
	Images     map[string]string      `json:"images"`
	Compose    composeModel           `json:"compose"`
	Scenarios  map[string]Scenario    `json:"scenarios"`
	Comparison *Comparison            `json:"comparison,omitempty"`
	Run        *savedRun              `json:"run,omitempty"`
}

func (a Archive) text() string {
	msg := a.Path + " (" + a.Platform + ")"
	if len(a.Required) > 0 {
		msg += "\nRequired for replay: " + strings.Join(a.Required, ", ")
	}
	return msg
}

func (e Experiment) export(ctx context.Context, target string) (Archive, error) {
	var info Archive
	if _, err := os.Lstat(target); err == nil {
		return info, fmt.Errorf("%s already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return info, err
	}
	m, err := e.manifest(ctx)
	if err != nil {
		return info, err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".stacklab-export-")
	if err != nil {
		return info, err
	}
	defer os.Remove(file.Name())
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	err = m.write(ctx, e.Directory, tw)
	if err = errors.Join(err, tw.Close(), gz.Close(), file.Close()); err != nil {
		return info, err
	}
	if err := os.Link(file.Name(), target); err != nil {
		return info, err
	}
	return Archive{Path: target, Platform: m.Platform, Required: m.Required}, nil
}

func (e Experiment) manifest(ctx context.Context) (manifest, error) {
	m := manifest{Version: 1, Name: e.Name, Base: e.Base, Scenarios: e.Scenarios, Images: map[string]string{}}
	model, err := e.freshModel()
	if err != nil {
		return m, err
	}
	if len(model.Configs) > 0 || len(model.Secrets) > 0 {
		return m, errors.New("use image files or runtime environment variables instead of local Compose secrets or configs for replay")
	}
	m.Compose = model
	if err := readJSON(filepath.Join(e.Directory, "builds.json"), &m.Sources); err != nil {
		return m, err
	}
	if err := readJSON(filepath.Join(e.Directory, "comparison.json"), &m.Comparison); err != nil && !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	if m.Comparison != nil {
		for _, v := range []*Variant{&m.Comparison.A, &m.Comparison.B} {
			for i := range v.Runs {
				v.Runs[i].Output = ""
				v.Runs[i].Error = ""
			}
		}
	}
	if err := readJSON(filepath.Join(e.Directory, "run.json"), &m.Run); err != nil && !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	if m.Run != nil {
		m.Run.Result.Output = ""
		m.Run.Result.Error = ""
	}
	if err := m.portableEnvironment(e.PublicEnvironment); err != nil {
		return m, err
	}
	for _, name := range slices.Sorted(maps.Keys(model.Services)) {
		id, platform, err := e.serviceImage(ctx, name)
		if err != nil {
			return m, err
		}
		if m.Platform != "" && platform != m.Platform {
			return m, errors.New("all images must run on the same platform")
		}
		m.Platform = platform
		m.Images[name] = id
		delete(model.Services[name], "image")
	}
	return m, nil
}

var envKey = regexp.MustCompile(`[^A-Z0-9_]`)

func (m *manifest) portableEnvironment(public []string) error {
	inputs := map[string]bool{}
	private := map[string]string{}
	var commands []any
	for _, scenario := range m.Scenarios {
		commands = append(commands, scenario.Command)
	}
	for name, s := range m.Compose.Services {
		for _, field := range []string{"command", "entrypoint", "healthcheck", "labels", "logging", "post_start", "pre_stop"} {
			if s[field] != nil {
				commands = append(commands, s[field])
			}
		}
		env, _ := s["environment"].(object)
		for key := range env {
			if slices.Contains(public, name+"."+key) {
				continue
			}
			variable := "STACKLAB_" + envKey.ReplaceAllString(strings.ToUpper(name+"_"+key), "_")
			if inputs[variable] {
				return fmt.Errorf("ambiguous replay variable %s", variable)
			}
			inputs[variable] = true
			if value, ok := env[key].(string); ok && value != "" {
				private[name+"."+key] = value
			}
			env[key] = "${" + variable + "-}"
		}
	}
	payload, err := json.Marshal(commands)
	if err != nil {
		return err
	}
	for key, value := range private {
		encoded, _ := json.Marshal(value)
		if bytes.Contains(payload, encoded[1:len(encoded)-1]) {
			return fmt.Errorf("private variable %s also appears outside the environment; reference it at runtime or mark it public if safe", key)
		}
	}
	m.Required = slices.Sorted(maps.Keys(inputs))
	return nil
}

var imageID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (e Experiment) serviceImage(ctx context.Context, name string) (string, string, error) {
	raw, err := e.compose(ctx, "ps", "--all", "-q", name)
	if err != nil {
		return "", "", err
	}
	containers := strings.Fields(string(raw))
	if len(containers) == 0 {
		return "", "", fmt.Errorf("start %s before exporting service %s", e.Name, name)
	}
	raw, err = run(ctx, e.Directory, "docker", append([]string{"container", "inspect", "--format", "{{.Image}}"}, containers...)...)
	if err != nil {
		return "", "", err
	}
	ids := slices.Compact(strings.Fields(string(raw)))
	if len(ids) != 1 {
		return "", "", fmt.Errorf("expected one image for service %s", name)
	}
	raw, err = run(ctx, e.Directory, "docker", "image", "inspect", "--format", "{{.Id}} {{.Os}}/{{.Architecture}}", ids[0])
	if err != nil {
		return "", "", err
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 || !imageID.MatchString(strings.TrimPrefix(fields[0], "sha256:")) {
		return "", "", fmt.Errorf("unexpected image identity for %s", name)
	}
	return strings.TrimPrefix(fields[0], "sha256:"), fields[1], nil
}

func (m manifest) imageIDs() []string {
	return slices.Compact(slices.Sorted(maps.Values(m.Images)))
}

func (m manifest) write(ctx context.Context, dir string, tw *tar.Writer) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(data))}); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, "images-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, id := range m.imageIDs() {
		path := filepath.Join(tmp, id+".tar")
		if _, err := run(ctx, dir, "docker", "image", "save", "--output", path, id); err != nil {
			return err
		}
		if err := addImage(tw, path); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func addImage(tw *tar.Writer, path string) error {
	source, err := os.Open(path)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "images/" + info.Name(), Mode: 0600, Size: info.Size()}); err != nil {
		return err
	}
	_, err = io.Copy(tw, source)
	return err
}
