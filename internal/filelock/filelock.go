// Package filelock holds exclusive kernel locks on stable files. Closing the
// descriptor or exiting the process releases a reservation. Lock files must
// stay in place so all processes continue locking the same file.
package filelock

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

var ErrBusy = errors.New("file is locked")

type Lock struct {
	file *os.File
	once sync.Once
	err  error
}

// Try reserves path immediately or returns ErrBusy when another owner holds it.
func Try(path string) (*Lock, error) {
	return acquire(context.Background(), path, false)
}

// Acquire waits for a reservation until ctx is cancelled.
func Acquire(ctx context.Context, path string) (*Lock, error) {
	return acquire(ctx, path, true)
}

func acquire(ctx context.Context, path string, wait bool) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = tryLock(f)
		if err == nil {
			return &Lock{file: f}, nil
		}
		if !wait || !errors.Is(err, ErrBusy) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Millisecond):
		}
	}
	_ = f.Close()
	return nil, err
}

func (l *Lock) Close() error {
	l.once.Do(func() {
		l.err = errors.Join(unlock(l.file), l.file.Close())
	})
	return l.err
}
