package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/internal/filelock"
)

const storeLockTimeout = 2 * time.Second

// NewShared opens the virtual network for processes sharing the same local
// database paths. Each store is read and updated under its own process lock.
// Stateless carrier, handset and socket requests do not acquire store locks.
func NewShared(database, defaultNumber string) (http.Handler, error) {
	profile, err := networkd.NewGrant(defaultNumber)
	if err != nil {
		return nil, err
	}
	if database == "" {
		return nil, errors.New("ranking database path is empty")
	}
	database, err = filepath.Abs(database)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(database), 0700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeLockTimeout)
	defer cancel()
	rankings, err := openSharedStore(ctx, database, openRankingServer)
	if err != nil {
		return nil, err
	}
	sms, err := openSharedStore(ctx, database+".sms.json", openSMSStore)
	if err != nil {
		return nil, err
	}
	koin, err := openSharedStore(ctx, database+".koin.json", openKOINStore)
	if err != nil {
		return nil, err
	}
	janggi, err := openSharedStore(ctx, database+".janggi.json", openJanggiStore)
	if err != nil {
		return nil, err
	}
	hero, err := openSharedStore(ctx, database+".hero.json", openHeroStore)
	if err != nil {
		return nil, err
	}
	nurse, err := openSharedStore(ctx, database+".nurse.json", openNurseStore)
	if err != nil {
		return nil, err
	}
	return handler(profile, rankings, sms, koin, janggi, hero, nurse), nil
}

func openSharedStore[T http.Handler](ctx context.Context, path string, open func(string) (T, error)) (http.Handler, error) {
	lockPath := path + ".lock"
	// Opening under the lock also serializes recovery of any backup left by
	// a process that exited during the database replacement.
	lock, err := filelock.Acquire(ctx, lockPath)
	if err != nil {
		return nil, err
	}
	_, err = open(path)
	if err = errors.Join(err, lock.Close()); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), storeLockTimeout)
		defer cancel()
		lock, err := filelock.Acquire(ctx, lockPath)
		if err != nil {
			http.Error(w, "virtual network store is unavailable", http.StatusServiceUnavailable)
			return
		}
		defer lock.Close()
		store, err := open(path)
		if err != nil {
			http.Error(w, "could not open virtual network store", http.StatusServiceUnavailable)
			return
		}
		store.ServeHTTP(w, r)
	}), nil
}
