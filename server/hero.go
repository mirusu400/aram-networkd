package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sync"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

type heroAccount struct {
	protocol.HeroAccount
	Receipts []socketReceipt `json:"receipts,omitempty"`
}

type heroStore struct {
	mu       sync.Mutex
	path     string
	accounts map[string]heroAccount
}

func openHeroStore(path string) (*heroStore, error) {
	s := &heroStore{path: path, accounts: make(map[string]heroAccount)}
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
	if len(data) > maxDatabaseSize || json.Unmarshal(data, &s.accounts) != nil || s.accounts == nil || len(s.accounts) > 4096 {
		return nil, errors.New("invalid Heroes Lore database")
	}
	for number, account := range s.accounts {
		if _, err := networkd.NewGrant(number); err != nil || number == "" || !account.Valid() || len(account.Receipts) > 8 {
			return nil, errors.New("invalid Heroes Lore account")
		}
		for _, r := range account.Receipts {
			if !protocol.ValidRequestID(r.ID) || len(r.Reply) < 53 || len(r.Reply) > 64 {
				return nil, errors.New("invalid Heroes Lore receipt")
			}
		}
	}
	return s, nil
}

func (s *heroStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Aram-Warehouse-Request")
	serveSocket(w, r, nil, func(kind, number string, frame []byte, limit uint64) ([]byte, int) {
		return s.exchange(kind, number, id, frame, limit)
	})
}

func (s *heroStore) exchange(kind, number, id string, frame []byte, limit uint64) ([]byte, int) {
	if kind != protocol.HeroService {
		return nil, http.StatusNotFound
	}
	if _, err := networkd.NewGrant(number); err != nil || number == "" {
		return nil, http.StatusBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.accounts[number]
	mutation := protocol.HeroWarehouseMutation(frame)
	hash := sha256.Sum256(frame)
	if mutation {
		if !protocol.ValidRequestID(id) {
			return nil, http.StatusBadRequest
		}
		for _, r := range old.Receipts {
			if r.ID != id {
				continue
			}
			if r.Frame != hash {
				return nil, http.StatusConflict
			}
			if uint64(len(r.Reply)) > limit {
				return nil, http.StatusUnprocessableEntity
			}
			return r.Reply, http.StatusOK
		}
	}
	state, reply, err := protocol.HeroExchange(old.HeroAccount, number, frame)
	if err != nil {
		return nil, http.StatusBadRequest
	}
	if uint64(len(reply)) > limit {
		return nil, http.StatusUnprocessableEntity
	}
	next := old
	next.HeroAccount = state
	if mutation {
		start := max(0, len(next.Receipts)-7)
		next.Receipts = append(slices.Clone(next.Receipts[start:]), socketReceipt{ID: id, Frame: hash, Reply: reply})
	}
	if reflect.DeepEqual(old, next) {
		return reply, http.StatusOK
	}
	if !exists && len(s.accounts) >= 4096 {
		return nil, http.StatusInsufficientStorage
	}
	all := maps.Clone(s.accounts)
	all[number] = next
	data, err := json.Marshal(all)
	if err != nil || len(data)+1 > maxDatabaseSize {
		return nil, http.StatusInsufficientStorage
	}
	if err := writeDatabase(s.path, ".aram-hero-*.json", json.RawMessage(data)); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	s.accounts = all
	return reply, http.StatusOK
}
