// Package desktop hosts a virtual handset network using app-private storage.
// Each open handset has a unique number among processes sharing the directory.
package desktop

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/internal/filelock"
	"github.com/mirusu400/aram-networkd/server"
)

type Session struct {
	Number  string
	Handler http.Handler
	slot    *filelock.Lock
}

// Open reserves the requested number, or the lowest free number starting at
// DefaultSubscriberNumber when requestedNumber is empty. Processes retain
// the reservation until Close or exit, independently of individual requests.
func Open(directory, requestedNumber string) (*Session, error) {
	if directory == "" {
		return nil, errors.New("virtual network directory is empty")
	}
	if requestedNumber != "" {
		if _, err := networkd.NewGrant(requestedNumber); err != nil {
			return nil, err
		}
	}
	slots := filepath.Join(directory, "handsets")
	if err := os.MkdirAll(slots, 0700); err != nil {
		return nil, err
	}
	number, slot, err := reserveNumber(slots, requestedNumber)
	if err != nil {
		return nil, err
	}
	handler, err := server.NewShared(filepath.Join(directory, "aram-rankings.json"), number)
	if err != nil {
		_ = slot.Close()
		return nil, err
	}
	return &Session{Number: number, Handler: handler, slot: slot}, nil
}

func reserveNumber(directory, requested string) (string, *filelock.Lock, error) {
	number := requested
	if number == "" {
		number = networkd.DefaultSubscriberNumber
	}
	for {
		slot, err := filelock.Try(filepath.Join(directory, number+".lock"))
		if err == nil {
			return number, slot, nil
		}
		if !errors.Is(err, filelock.ErrBusy) {
			return "", nil, err
		}
		if requested != "" {
			return "", nil, fmt.Errorf("virtual handset number %s is in use", requested)
		}
		value, _ := strconv.ParseUint(number, 10, 64)
		number = fmt.Sprintf("%0*d", len(networkd.DefaultSubscriberNumber), value+1)
		if len(number) > len(networkd.DefaultSubscriberNumber) {
			return "", nil, errors.New("no virtual handset number is available")
		}
	}
}

// Close releases the number for another handset. The databases and queued
// messages remain in the shared directory.
func (s *Session) Close() error { return s.slot.Close() }
