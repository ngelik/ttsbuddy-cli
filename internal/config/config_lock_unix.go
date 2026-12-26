//go:build darwin || linux

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

const (
	configMutationLockFile    = "config-mutation.lock"
	configMutationLockTimeout = 30 * time.Second
	configMutationLockPoll    = 25 * time.Millisecond
)

type configMutationLock struct{ file *os.File }

func acquireConfigMutationLock() (*configMutationLock, error) {
	file, err := lockFile(configMutationLockFile, "config mutation", configMutationLockTimeout)
	if err != nil {
		return nil, err
	}
	return &configMutationLock{file}, nil
}

func lockFile(name, label string, wait time.Duration) (*os.File, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open %s lock: %w", label, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		switch {
		case err == nil:
			return f, nil
		case !errors.Is(err, unix.EWOULDBLOCK):
			err = fmt.Errorf("acquire %s lock: %w", label, err)
		case wait == 0:
			err = ErrLoginInProgress
		case !time.Now().Before(deadline):
			err = fmt.Errorf("timed out waiting for %s lock", label)
		default:
			time.Sleep(configMutationLockPoll)
			continue
		}
		_ = f.Close()
		return nil, err
	}
}

func unlock(file **os.File, label string) error {
	f := *file
	if f == nil {
		return nil
	}
	*file = nil
	err := unix.Flock(int(f.Fd()), unix.LOCK_UN)
	closed := f.Close()
	if err != nil {
		return fmt.Errorf("release %s lock: %w", label, err)
	}
	return closed
}

func (l *configMutationLock) release() error {
	if l == nil {
		return nil
	}
	return unlock(&l.file, "config mutation")
}
