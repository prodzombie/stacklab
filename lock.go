package stacklab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func (e Experiment) lock(ctx context.Context) (func(), error) {
	dir := filepath.Join(filepath.Dir(filepath.Dir(e.Directory)), "locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, e.Name), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			file.Close()
			return nil, err
		}
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { file.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func openLocked(ctx context.Context, dir, name string) (Experiment, func(), error) {
	e, err := loadExperiment(dir, name)
	if err != nil {
		return e, nil, err
	}
	unlock, err := e.lock(ctx)
	return e, unlock, err
}
