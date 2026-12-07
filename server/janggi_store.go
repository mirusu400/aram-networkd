package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"

	networkd "github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

const maxJanggiDatabase = 8 << 20

type janggiDatabase struct {
	Version int `json:"janggi_version"`
	janggiState
}

type janggiStore struct {
	mu    sync.Mutex
	path  string
	state *janggiDatabase
}

func openJanggiStore(path string) (*janggiStore, error) {
	s := &janggiStore{path: path}
	return s, s.load()
}

func (s *janggiStore) load() error {
	db := &janggiDatabase{Version: 1}
	f, err := openDatabase(s.path)
	if errors.Is(err, os.ErrNotExist) {
		db.Players = make(map[string]*janggiPlayer)
		db.Rooms = make(map[uint32]*janggiRoom)
	} else {
		if err != nil {
			return err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxJanggiDatabase+1))
		if err != nil {
			return err
		}
		// Require an explicit version in an existing database.
		db.Version = 0
		if len(data) > maxJanggiDatabase || json.Unmarshal(data, db) != nil || db.Version != 1 || !db.valid() {
			return errors.New("invalid Janggi database")
		}
	}
	s.state = db
	return nil
}

func (s *janggiStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serveSocket(w, r, nil, func(_ string, number string, frame []byte, limit uint64) ([]byte, int) {
		return s.exchange(number, frame, limit)
	})
}

func (s *janggiStore) exchange(number string, frame []byte, limit uint64) ([]byte, int) {
	if _, err := networkd.NewGrant(number); err != nil {
		return nil, http.StatusBadRequest
	}
	var req protocol.JanggiRequest
	if len(frame) != 0 {
		var err error
		req, err = protocol.ParseJanggi(frame)
		if err != nil {
			return nil, http.StatusBadRequest
		}
		switch req.Category {
		case 1, 2:
			var reply []byte
			if req.Category == 1 {
				reply = protocol.JanggiFeeReply()
			} else {
				reply = protocol.JanggiNoticeReply()
			}
			if uint64(len(reply)) > limit {
				return nil, http.StatusUnprocessableEntity
			}
			return reply, http.StatusOK
		case 5:
		default:
			return nil, http.StatusUnprocessableEntity
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == nil {
		if err := s.load(); err != nil {
			return nil, http.StatusServiceUnavailable
		}
	}
	state := s.state
	if len(frame) == 0 {
		if p := state.Players[number]; p == nil || len(p.Pending) == 0 {
			return nil, http.StatusOK
		}
	}
	// Publish the new in-memory state only after its atomic disk replacement.
	// After a failed operation, the next request reloads the last commit.
	s.state = nil
	var reply []byte
	if len(frame) == 0 {
		p := state.Players[number]
		reply, p.Pending = p.Pending[0], p.Pending[1:]
	} else {
		var err error
		reply, err = state.command(number, req.Command, req.Payload)
		if err != nil {
			return nil, http.StatusBadRequest
		}
	}
	if uint64(len(reply)) > limit {
		return nil, http.StatusUnprocessableEntity
	}
	if !state.valid() {
		return nil, http.StatusInsufficientStorage
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	if len(data)+1 > maxJanggiDatabase {
		return nil, http.StatusInsufficientStorage
	}
	if err := writeDatabase(s.path, ".aram-janggi-*.json", json.RawMessage(data)); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	s.state = state
	return reply, http.StatusOK
}
