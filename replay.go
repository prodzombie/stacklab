package stacklab

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func (e Experiment) startImages(ctx context.Context) error {
	return e.up(ctx, "--no-build", "--pull", "never")
}

func replay(ctx context.Context, dir, path, name string) (Status, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return Status{}, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return Status{}, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	m, err := readManifest(tr)
	if err != nil {
		return Status{}, err
	}
	if name == "" {
		name = m.Name
	}
	e, err := experimentAt(dir, name)
	if err != nil {
		return Status{}, err
	}
	e.Replay = true
	e.Required = m.Required
	e.Base = m.Base
	e.Scenarios = m.Scenarios
	if e.waitTimeout, err = waitTimeout(dir); err != nil {
		return Status{}, err
	}
	if err := m.configureReplay(e.Project); err != nil {
		return Status{}, err
	}
	host, err := engine(ctx, dir)
	if err != nil {
		return Status{}, err
	}
	if platform := host.OS + "/" + host.Architecture; platform != m.Platform {
		return Status{}, fmt.Errorf("archive requires %s, engine runs %s", m.Platform, platform)
	}
	if err := initState(dir); err != nil {
		return Status{}, err
	}
	unlock, err := e.lock(ctx)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	if err := os.MkdirAll(filepath.Dir(e.Directory), 0700); err != nil {
		return Status{}, err
	}
	if err := os.Mkdir(e.Directory, 0700); err != nil {
		return Status{}, err
	}
	if err := m.restore(ctx, e, tr, gz); err != nil {
		return Status{}, errors.Join(err, os.RemoveAll(e.Directory))
	}
	if err := e.startImages(ctx); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if downErr := e.down(cleanup); downErr != nil {
			return Status{}, errors.Join(err, downErr)
		}
		return Status{}, errors.Join(err, os.RemoveAll(e.Directory))
	}
	return e.status(ctx)
}

func readManifest(tr *tar.Reader) (manifest, error) {
	var m manifest
	header, err := tr.Next()
	if err != nil {
		return m, err
	}
	if header.Typeflag != tar.TypeReg || header.Name != "manifest.json" || header.Size > 16<<20 {
		return m, errors.New("expected a Stacklab manifest")
	}
	data, err := io.ReadAll(tr)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.Version != 1 || len(m.Images) == 0 || len(m.Compose.Services) != len(m.Images) {
		return m, errors.New("incomplete or unsupported Stacklab manifest")
	}
	return m, nil
}

func requireInputs(keys []string) error {
	for _, key := range keys {
		if os.Getenv(key) == "" {
			return fmt.Errorf("set %s for replay", key)
		}
	}
	return nil
}

func (m manifest) configureReplay(project string) error {
	if err := requireInputs(m.Required); err != nil {
		return err
	}
	for _, s := range m.Scenarios {
		if err := s.check(); err != nil {
			return err
		}
	}
	if len(m.Compose.Configs) > 0 || len(m.Compose.Secrets) > 0 {
		return errors.New("archive references local files")
	}
	for name, s := range m.Compose.Services {
		if !validName.MatchString(name) || !imageID.MatchString(m.Images[name]) {
			return fmt.Errorf("invalid service or image for %q", name)
		}
		if s == nil || s["privileged"] == true || s["build"] != nil || s["container_name"] != nil || s["env_file"] != nil || s["devices"] != nil {
			return fmt.Errorf("nonportable service %s", name)
		}
		for _, vol := range entries(s, "volumes") {
			if vol["type"] != "volume" && vol["type"] != "tmpfs" {
				return fmt.Errorf("nonportable mount on %s", name)
			}
		}
		for _, p := range entries(s, "ports") {
			delete(p, "published")
			p["host_ip"] = "127.0.0.1"
		}
		s["image"] = "localhost/" + project + "-" + name + ":replay"
		s["pull_policy"] = "never"
	}
	for _, resources := range []map[string]object{m.Compose.Networks, m.Compose.Volumes} {
		for name, value := range resources {
			if value == nil {
				return fmt.Errorf("invalid resource %s", name)
			}
			value["name"] = project + "_" + name
		}
	}
	return m.Compose.checkIsolation(project)
}

func (m manifest) restore(ctx context.Context, e Experiment, tr *tar.Reader, gz *gzip.Reader) error {
	for _, id := range m.imageIDs() {
		header, err := tr.Next()
		if err != nil {
			return err
		}
		if header.Name != "images/"+id+".tar" || header.Typeflag != tar.TypeReg {
			return fmt.Errorf("expected Docker image %s", id)
		}
		if err := loadImage(ctx, e.Directory, tr, id); err != nil {
			return err
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		return errors.New("unexpected archive content")
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return err
	}
	for name, id := range m.Images {
		tag := m.Compose.Services[name]["image"].(string)
		if _, err := run(ctx, e.Directory, "docker", "image", "tag", id, tag); err != nil {
			return err
		}
	}
	files := map[string]any{"experiment.json": e, "compose.json": m.Compose, "builds.json": m.Sources}
	if m.Run != nil {
		files["run.json"] = m.Run
	}
	if m.Comparison != nil {
		files["comparison.json"] = m.Comparison
	}
	for path, value := range files {
		if err := saveNew(filepath.Join(e.Directory, path), value); err != nil {
			return err
		}
	}
	return nil
}

func loadImage(ctx context.Context, dir string, src io.Reader, id string) error {
	f, err := os.CreateTemp(dir, "image-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, src)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if _, err := run(ctx, dir, "docker", "image", "load", "--input", f.Name()); err != nil {
		return err
	}
	_, err = run(ctx, dir, "docker", "image", "inspect", "--format", "{{.Id}}", id)
	return err
}
