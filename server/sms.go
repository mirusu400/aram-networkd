package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	networkd "github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

const (
	maxSMSInbox     = 64
	maxSMSPending   = 1024
	maxSMSReceipts  = 16384
	maxSMSStoreSize = 4 << 20
)

type smsEntry struct {
	ID        string `json:"id"`
	Sender    string `json:"sender"`
	Recipient string `json:"recipient"`
	Payload   []byte `json:"payload,omitempty"`
	Digest    string `json:"digest,omitempty"`
}

// Pending is ordered by send time and Receipts by acknowledgement time.
// Only receipts may be evicted. Both lists and their order survive restart.
type smsDatabase struct {
	Version  int        `json:"virtual_sms_version"`
	Pending  []smsEntry `json:"pending"`
	Receipts []smsEntry `json:"receipts"`
}

type smsStore struct {
	mu       sync.Mutex
	path     string
	db       smsDatabase
	receipts map[string]smsEntry
}

func validSMSNumber(number string) bool {
	_, err := networkd.NewGrant(number)
	return err == nil
}

func openSMSStore(path string) (*smsStore, error) {
	s := &smsStore{path: path, db: smsDatabase{Version: 1}, receipts: make(map[string]smsEntry)}
	f, err := openDatabase(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSMSStoreSize+1))
	if err != nil {
		return nil, err
	}
	var db smsDatabase
	err = json.Unmarshal(data, &db)
	if err != nil || len(data) > maxSMSStoreSize || db.Version != 1 || len(db.Pending) > maxSMSPending || len(db.Receipts) > maxSMSReceipts {
		return nil, fmt.Errorf("invalid virtual SMS database %q", path)
	}
	seen := make(map[string]bool)
	counts := make(map[string]int)
	for _, list := range [][]smsEntry{db.Pending, db.Receipts} {
		for _, e := range list {
			if seen[e.ID] || !protocol.ValidSMSID(e.ID) || !validSMSNumber(e.Sender) || !validSMSNumber(e.Recipient) {
				return nil, errors.New("invalid virtual SMS database entry")
			}
			seen[e.ID] = true
		}
	}
	for _, e := range db.Pending {
		counts[e.Recipient]++
		if counts[e.Recipient] > maxSMSInbox || len(e.Payload) < 1 || len(e.Payload) > protocol.MaxSMSPayload || e.Digest != "" {
			return nil, errors.New("invalid pending virtual SMS")
		}
	}
	for _, e := range db.Receipts {
		if len(e.Payload) != 0 || len(e.Digest) != sha256.Size*2 || strings.Trim(e.Digest, "0123456789abcdef") != "" {
			return nil, errors.New("invalid virtual SMS receipt")
		}
		s.receipts[e.ID] = e
	}
	s.db = db
	return s, nil
}

func smsDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func (s *smsStore) save(next smsDatabase) int {
	if err := writeDatabase(s.path, ".aram-sms-*.json", next); err != nil {
		return http.StatusServiceUnavailable
	}
	s.db = next
	return http.StatusNoContent
}

func (s *smsStore) send(msg smsEntry) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if receipt, ok := s.receipts[msg.ID]; ok {
		if receipt.Sender == msg.Sender && receipt.Recipient == msg.Recipient && receipt.Digest == smsDigest(msg.Payload) {
			return http.StatusNoContent
		}
		return http.StatusConflict
	}
	inboxSize := 0
	for _, e := range s.db.Pending {
		if e.ID == msg.ID {
			if e.Sender == msg.Sender && e.Recipient == msg.Recipient && bytes.Equal(e.Payload, msg.Payload) {
				return http.StatusNoContent
			}
			return http.StatusConflict
		}
		if e.Recipient == msg.Recipient {
			inboxSize++
		}
	}
	if inboxSize >= maxSMSInbox || len(s.db.Pending) >= maxSMSPending {
		return http.StatusTooManyRequests
	}
	next := s.db
	next.Pending = append(slices.Clone(next.Pending), msg)
	return s.save(next)
}

func (s *smsStore) peek(recipient string) (smsEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.db.Pending {
		if e.Recipient == recipient {
			return e, true
		}
	}
	return smsEntry{}, false
}

func (s *smsStore) ack(recipient, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if receipt, ok := s.receipts[id]; ok && receipt.Recipient == recipient {
		return http.StatusNoContent
	}
	head := -1
	for i, e := range s.db.Pending {
		if e.Recipient != recipient {
			continue
		}
		if head < 0 {
			head = i
		}
		if e.ID != id {
			continue
		}
		if i != head {
			return http.StatusConflict
		}
		e.Digest, e.Payload = smsDigest(e.Payload), nil
		next := s.db
		next.Pending = slices.Delete(slices.Clone(next.Pending), i, i+1)
		var evicted string
		if len(next.Receipts) == maxSMSReceipts {
			evicted = next.Receipts[0].ID
			next.Receipts = next.Receipts[1:]
		}
		next.Receipts = append(slices.Clone(next.Receipts), e)
		if code := s.save(next); code != http.StatusNoContent {
			return code
		}
		delete(s.receipts, evicted)
		s.receipts[id] = e
		return http.StatusNoContent
	}
	return http.StatusNotFound
}

func (s *smsStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/v1/sms/")
	expected := map[string]int{"send": 3, "ack": 2, "peek": 1}[action]
	if len(r.URL.RawQuery) > 128 {
		http.Error(w, "virtual SMS query too long", http.StatusBadRequest)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	number, id, recipient := query.Get("number"), query.Get("id"), query.Get("to")
	if err != nil || len(query) != expected || len(query["number"]) != 1 || !validSMSNumber(number) ||
		(action != "peek" && (len(query["id"]) != 1 || !protocol.ValidSMSID(id))) ||
		(action == "send" && (len(query["to"]) != 1 || !validSMSNumber(recipient))) {
		http.Error(w, "invalid virtual SMS parameters", http.StatusBadRequest)
		return
	}
	limit := int64(0)
	if action == "send" {
		limit = protocol.MaxSMSPayload
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "virtual SMS body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid virtual SMS body", http.StatusBadRequest)
		}
		return
	}
	switch action {
	case "send":
		if len(payload) == 0 {
			http.Error(w, "virtual SMS body is empty", http.StatusBadRequest)
			return
		}
		w.WriteHeader(s.send(smsEntry{ID: id, Sender: number, Recipient: recipient, Payload: payload}))
	case "ack":
		w.WriteHeader(s.ack(number, id))
	case "peek":
		e, ok := s.peek(number)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Aram-Sms-Id", e.ID)
		w.Header().Set("Aram-Sms-Sender", e.Sender)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(e.Payload)
	}
}
