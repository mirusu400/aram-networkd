package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
)

func TestKOINRejectsSupersededAndUnaffordableConfirmations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wallet.json")
	store, err := openKOINStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const number = "1234"
	check := protocol.KOINRequest{Product: "00635C008", Price: 29}
	pay := check
	pay.Purchase = true
	store.wallets[number] = koinWallet{Balance: 30, Checkouts: make(map[string]koinCheckout)}
	_, stale, _ := store.exchange(check, number, "")
	_, current, _ := store.exchange(check, number, "")
	if _, _, status := store.exchange(pay, number, stale); status != http.StatusConflict {
		t.Fatal("stale checkout debited the current wallet")
	}
	if _, _, status := store.exchange(pay, number, current); status != http.StatusOK {
		t.Fatalf("purchase status %d", status)
	}
	_, second, _ := store.exchange(check, number, "")
	if reply, _, status := store.exchange(pay, number, second); status != http.StatusConflict || len(reply) != 0 {
		t.Fatal("sent successful confirmation for insufficient KOIN")
	}
	if _, _, status := store.exchange(pay, number, current); status != http.StatusOK {
		t.Fatal("lost the receipt for the completed purchase")
	}
	reopened, err := openKOINStore(path)
	if err != nil || reopened.wallets[number].Balance != 1 {
		t.Fatalf("remaining balance after restart: %v %v", reopened, err)
	}
}
