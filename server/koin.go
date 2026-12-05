package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"sync"

	networkd "github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

// The original client checks a product's price and balance before confirming.
// Keep each open checkout and its last acknowledgement alongside the balance so
// a restored handset can complete its purchase, including after a lost reply.
type koinCheckout struct {
	Open string `json:"open,omitempty"`
	Paid string `json:"paid,omitempty"`
}

type koinWallet struct {
	Balance   int                     `json:"balance"`
	Checkouts map[string]koinCheckout `json:"checkouts"`
}

type koinStore struct {
	mu      sync.Mutex
	path    string
	wallets map[string]koinWallet
}

const maxKOINWallets = 4096

func openKOINStore(path string) (*koinStore, error) {
	s := &koinStore{path: path, wallets: make(map[string]koinWallet)}
	f, err := openDatabase(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// 4,096 handsets with seven bounded product records each fit within 4 MiB.
	data, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 4<<20 || json.Unmarshal(data, &s.wallets) != nil || s.wallets == nil || len(s.wallets) > maxKOINWallets {
		return nil, fmt.Errorf("invalid KOIN database %q", path)
	}
	for number, wallet := range s.wallets {
		if _, err := networkd.NewGrant(number); err != nil || wallet.Balance < 0 || wallet.Balance > protocol.InitialKOIN || len(wallet.Checkouts) == 0 {
			return nil, fmt.Errorf("invalid KOIN account in %q", path)
		}
		for product, checkout := range wallet.Checkouts {
			if protocol.KOINPrice(product) == 0 || checkout.Open == checkout.Paid ||
				(checkout.Open != "" && !protocol.ValidRequestID(checkout.Open)) || (checkout.Paid != "" && !protocol.ValidRequestID(checkout.Paid)) {
				return nil, fmt.Errorf("invalid KOIN checkout in %q", path)
			}
		}
	}
	return s, nil
}

func (s *koinStore) ServeHTTP(w http.ResponseWriter, r *http.Request) { serveSocket(w, r, s, nil) }

func (s *koinStore) exchange(op protocol.KOINRequest, number, id string) (reply []byte, checkoutID string, status int) {
	if _, err := networkd.NewGrant(number); err != nil || (id != "" && !protocol.ValidRequestID(id)) {
		return nil, "", http.StatusBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wallet, exists := s.wallets[number]
	if !exists {
		if len(s.wallets) >= maxKOINWallets {
			return nil, "", http.StatusInsufficientStorage
		}
		wallet = koinWallet{Balance: protocol.InitialKOIN, Checkouts: make(map[string]koinCheckout)}
	}
	checkout := wallet.Checkouts[op.Product]
	if op.Purchase {
		// A client restored during checkout has no transport token. Its handset
		// still owns the durable pending checkout or its last acknowledgement.
		if id == "" {
			id = checkout.Open
			if id == "" {
				id = checkout.Paid
			}
		}
		if id != "" && id == checkout.Paid {
			return op.Response(wallet.Balance), id, http.StatusOK
		}
		if id == "" || id != checkout.Open || wallet.Balance < op.Price {
			// The game treats the SKN_U tag alone as success.
			return nil, "", http.StatusConflict
		}
		checkout.Paid, checkout.Open = id, ""
		wallet.Balance -= op.Price
	} else {
		var token [16]byte
		rand.Read(token[:])
		id = hex.EncodeToString(token[:])
		checkout.Open = id
	}
	wallet.Checkouts = maps.Clone(wallet.Checkouts)
	wallet.Checkouts[op.Product] = checkout
	next := maps.Clone(s.wallets)
	next[number] = wallet
	if err := writeDatabase(s.path, ".aram-koin-*", next); err != nil {
		return nil, "", http.StatusServiceUnavailable
	}
	s.wallets = next
	return op.Response(wallet.Balance), id, http.StatusOK
}
