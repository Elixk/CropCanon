// SPDX-License-Identifier: MIT
//go:build unix

package ocrreview

import (
	"errors"
	"os"
	"syscall"
)

// A kernel lock is released even if a worker exits mid-recognition.
func lockPage(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { file.Close() }, nil
}
