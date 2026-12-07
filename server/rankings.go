package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	shared "github.com/mirusu400/aram-networkd/protocol"
)

const (
	maxRequestBody  = 4096
	maxDatabaseSize = 1 << 20
)

type rankingServer struct {
	mu      sync.Mutex
	path    string
	entries []shared.RankingEntry
}

func openRankingServer(path string) (*rankingServer, error) {
	if path == "" {
		return nil, errors.New("ranking database path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	s := &rankingServer{path: path}
	f, err := openDatabase(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDatabaseSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDatabaseSize {
		return nil, errors.New("ranking database exceeds size limit")
	}
	if err = json.Unmarshal(data, &s.entries); err != nil {
		return nil, fmt.Errorf("decode ranking database: %w", err)
	}
	if s.entries == nil || !shared.ValidRankingEntries(s.entries) {
		return nil, errors.New("invalid ranking database entries")
	}
	return s, nil
}

func rankingURL(r *http.Request) (string, bool) {
	dest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v1/")
	rawURL := "http://" + dest
	if r.URL.RawQuery != "" {
		rawURL += "?" + r.URL.RawQuery
	}
	return rawURL, ok && shared.IsLocalHTTPURL(rawURL)
}

func (s *rankingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.EscapedPath() == "/v1/socket" {
		serveSocket(w, r, nil, s.brewExchange)
		return
	}
	if len(r.RequestURI) > 8192 {
		http.Error(w, "URI too long", http.StatusRequestURITooLong)
		return
	}
	rawURL, ok := rankingURL(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "unsupported request method", http.StatusMethodNotAllowed)
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read request", http.StatusBadRequest)
		}
		return
	}
	body, status, err := s.exchange(r.Method, rawURL, payload)
	if err != nil {
		log.Printf("save ranking database: %v", err)
		http.Error(w, "could not save ranking", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain")
	if shared.IsRankingPageURL(rawURL) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(int(status))
	_, _ = w.Write(body)
}

func (s *rankingServer) exchange(method, rawURL string, payload []byte) ([]byte, int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, body, status := shared.ResolveRankingRequest(s.entries, method, rawURL, payload)
	if !slices.Equal(next, s.entries) {
		if err := s.persist(next); err != nil {
			return nil, 0, err
		}
		s.entries = next
	}
	return body, status, nil
}

func (s *rankingServer) persist(next []shared.RankingEntry) error {
	return writeDatabase(s.path, ".aram-rankings-*.json", next)
}

func writeDatabase(path, pattern string, value any) error {
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(value); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return installDatabase(f.Name(), path)
}

// Keep the previous database recoverable during replacement, including on
// filesystems where rename-over-existing is not atomic. openDatabase restores
// the .bak if the process stops between the two renames.
func installDatabase(temp, path string) error {
	previous, err := regularDatabaseFile(path)
	if err != nil {
		return err
	}
	backup := path + ".bak"
	existing, err := regularDatabaseFile(backup)
	if err != nil {
		return err
	}
	if !previous {
		return os.Rename(temp, path)
	}
	if existing {
		archive, err := os.CreateTemp(filepath.Dir(path), filepath.Base(backup)+"-preserved-*")
		if err != nil {
			return err
		}
		if err = archive.Close(); err == nil {
			err = os.Rename(backup, archive.Name())
		}
		if err != nil {
			_ = os.Remove(archive.Name())
			return err
		}
	}
	if err := os.Rename(path, backup); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		return errors.Join(err, os.Rename(backup, path))
	}
	_ = os.Remove(backup)
	return nil
}

func regularDatabaseFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("database path %q is not a regular file", path)
	}
	return true, nil
}

func openDatabase(path string) (*os.File, error) {
	exists, err := regularDatabaseFile(path)
	if err != nil {
		return nil, err
	}
	if !exists {
		backup := path + ".bak"
		exists, err := regularDatabaseFile(backup)
		if err != nil {
			return nil, err
		}
		if exists {
			if err := os.Rename(backup, path); err != nil {
				return nil, err
			}
		}
	}
	return os.Open(path)
}
