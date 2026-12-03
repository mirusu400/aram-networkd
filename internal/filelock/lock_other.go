//go:build !windows && !linux && !darwin

package filelock

import (
	"errors"
	"os"
)

const Supported = false

func tryLock(*os.File) error {
	return errors.New("shared virtual network storage is unsupported on this platform")
}

func unlock(*os.File) error { return nil }
