package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/internal/filelock"
)

// Each named handset owns its number even while it is offline. The immutable
// marker is published only after the whole name has been written.
func (s *Session) Profiles() (map[string]string, error) {
	dir := filepath.Join(s.directory, "handsets")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	profiles := make(map[string]string)
	for _, entry := range entries {
		number, ok := strings.CutSuffix(entry.Name(), ".profile")
		if !ok {
			continue
		}
		if _, err := networkd.NewGrant(number); err != nil || number == "" {
			return nil, errors.New("invalid saved handset profile number")
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		name := string(data)
		if !validProfileName(name) || profiles[name] != "" {
			return nil, errors.New("invalid saved handset profile name")
		}
		profiles[name] = number
	}
	return profiles, nil
}

func validProfileName(name string) bool {
	return strings.TrimSpace(name) == name && name != "" && utf8.ValidString(name) &&
		utf8.RuneCountInString(name) <= 40 && strings.IndexFunc(name, unicode.IsControl) < 0
}

// SelectProfile opens an existing profile. With create set, it creates a new
// profile, keeping the current number if it is unnamed. A successful call may
// return s. The caller releases the previous session only when it is replaced.
func (s *Session) SelectProfile(name string, create bool) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("virtual handset session is closed")
	}
	name = strings.TrimSpace(name)
	if !validProfileName(name) {
		return nil, errors.New("Enter a profile name of 1–40 printable characters")
	}
	dir := filepath.Join(s.directory, "handsets")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lock, err := filelock.Acquire(ctx, filepath.Join(dir, "profiles.lock"))
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	profiles, err := s.Profiles()
	if err != nil {
		return nil, err
	}
	number := profiles[name]
	if !create {
		if number == "" {
			return nil, errors.New("Choose an existing handset profile")
		}
		if number == s.Number {
			return s, nil
		}
		next, err := Open(s.directory, number)
		if errors.Is(err, filelock.ErrBusy) {
			return nil, errors.New("This handset profile is already in use")
		}
		return next, err
	}
	if number != "" {
		return nil, errors.New("A handset profile with that name already exists")
	}
	next := s
	for _, registered := range profiles {
		if registered == s.Number {
			next, err = Open(s.directory, "")
			if err != nil {
				return nil, err
			}
			break
		}
	}
	if err := writeProfile(dir, next.Number, name); err != nil {
		if next != s {
			next.Close()
		}
		return nil, err
	}
	return next, nil
}

func writeProfile(directory, number, name string) error {
	tmp, err := os.CreateTemp(directory, ".profile-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(name); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(directory, number+".profile"))
}
