package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"sync"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

const nurseHandsets = 4096
const nurseInboxSize = 64
const nurseReceipts = 8

type nurseGift struct {
	From   string
	Amount int
}
type socketReceipt struct {
	ID    string
	Frame [32]byte
	Reply []byte
}
type nurseAccount struct {
	Gifts    []nurseGift     `json:",omitempty"`
	Receipts []socketReceipt `json:",omitempty"`
}
type nurseStore struct {
	mu       sync.Mutex
	path     string
	accounts map[string]nurseAccount
}

func openNurseStore(path string) (*nurseStore, error) {
	s := &nurseStore{path: path, accounts: make(map[string]nurseAccount)}
	f, err := openDatabase(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxDB = 32 << 20
	b, err := io.ReadAll(io.LimitReader(f, maxDB+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDB || json.Unmarshal(b, &s.accounts) != nil || s.accounts == nil || len(s.accounts) > nurseHandsets {
		return nil, fmt.Errorf("invalid Nurse Tycoon gift database %q", path)
	}
	for number, box := range s.accounts {
		if _, err := networkd.NewGrant(number); err != nil || number == "" || len(box.Gifts) > nurseInboxSize || len(box.Receipts) > nurseReceipts {
			return nil, errors.New("invalid Nurse Tycoon gift account")
		}
		for _, entry := range box.Gifts {
			if _, err := networkd.NewGrant(entry.From); err != nil || entry.From == "" || entry.Amount <= 0 || entry.Amount > 999999999 {
				return nil, errors.New("invalid Nurse Tycoon gift")
			}
		}
		for _, r := range box.Receipts {
			if !protocol.ValidRequestID(r.ID) || len(r.Reply) > 128 {
				return nil, errors.New("invalid Nurse Tycoon gift receipt")
			}
		}
	}
	return s, nil
}

func (s *nurseStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Aram-Gift-Request")
	if !protocol.ValidRequestID(id) || r.URL.Query().Get("offset") != "0" {
		http.Error(w, "invalid gift request", http.StatusBadRequest)
		return
	}
	serveSocket(w, r, nil, func(kind, number string, frame []byte, limit uint64) ([]byte, int) {
		return s.exchange(kind, number, id, frame, limit)
	})
}

// The title credits and debits its own saved currency. The server owns the
// transfer in between, including the exact receipt needed to replay a lost reply.
func (s *nurseStore) exchange(kind, number, id string, frame []byte, limit uint64) ([]byte, int) {
	op, n, err := protocol.ParseNurse(kind, frame)
	if kind != protocol.NurseGifts || err != nil || n == 0 || n != len(frame) {
		return nil, http.StatusBadRequest
	}
	if _, err := networkd.NewGrant(number); err != nil || number == "" {
		return nil, http.StatusBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sender := s.accounts[number]
	hash := sha256.Sum256(frame)
	for _, r := range sender.Receipts {
		if r.ID == id {
			if r.Frame != hash {
				return nil, http.StatusConflict
			}
			if uint64(len(r.Reply)) > limit {
				return nil, http.StatusUnprocessableEntity
			}
			return r.Reply, http.StatusOK
		}
	}
	next := maps.Clone(s.accounts)
	var reply []byte
	switch {
	case op.To != "":
		dest := next[op.To]
		if len(dest.Gifts) >= nurseInboxSize {
			return nil, http.StatusConflict
		}
		dest.Gifts = append(slices.Clone(dest.Gifts), nurseGift{From: number, Amount: op.Amount})
		next[op.To] = dest
		reply = protocol.NurseGiftSent(op.Amount)
	case len(sender.Gifts) > 0:
		gift := sender.Gifts[0]
		sender.Gifts = slices.Clone(sender.Gifts[1:])
		next[number] = sender
		reply = protocol.NurseGiftReply(gift.From, gift.Amount)
	default:
		reply = protocol.NurseGiftReply("", 0)
	}
	if uint64(len(reply)) > limit {
		return nil, http.StatusUnprocessableEntity
	}
	sender = next[number] // self-gifts use the same account on both sides
	start := max(0, len(sender.Receipts)+1-nurseReceipts)
	sender.Receipts = append(slices.Clone(sender.Receipts[start:]), socketReceipt{ID: id, Frame: hash, Reply: reply})
	next[number] = sender
	if len(next) > nurseHandsets {
		return nil, http.StatusServiceUnavailable
	}
	if err := writeDatabase(s.path, ".aram-nurse-*", next); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	s.accounts = next
	return reply, http.StatusOK
}
