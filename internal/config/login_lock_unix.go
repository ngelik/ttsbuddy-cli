//go:build darwin || linux

package config

import (
	"errors"
	"os"
)

var ErrLoginInProgress = errors.New("another auth login is already running")

type LoginLock struct{ file *os.File }

func AcquireLoginLock() (*LoginLock, error) {
	f, err := lockFile("auth-login.lock", "login", 0)
	if err != nil {
		return nil, err
	}
	return &LoginLock{f}, nil
}

func (l *LoginLock) Release() error {
	if l == nil {
		return nil
	}
	return unlock(&l.file, "login")
}
