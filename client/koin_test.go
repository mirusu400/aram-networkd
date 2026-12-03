package client

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/mirusu400/aram-networkd/server"
)

func TestDemonHunterWalletAcrossEmbeddedAndStandaloneSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rankings.json")
	open := func() http.Handler {
		t.Helper()
		h, err := server.New(path, "0001")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	embedded := func(number string) *NetworkSession {
		t.Helper()
		s, err := NewEmbeddedSession(open(), number)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var lose atomic.Bool
	service := open()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Aram-Checkout") != "" && lose.Swap(false) {
			recorder := httptest.NewRecorder()
			service.ServeHTTP(recorder, r)
			if recorder.Code != http.StatusOK {
				t.Errorf("lost successful checkout: %d", recorder.Code)
			}
			http.Error(w, "lost reply", http.StatusBadGateway)
			return
		}
		service.ServeHTTP(w, r)
	}))
	defer h.Close()
	remote, err := NewNetworkSession(h.URL, "0001")
	if err != nil {
		t.Fatal(err)
	}
	const balance = "CKN_C|0|demon|0|00635C008"
	const purchase = "CKN_U|0|demon|05590091|00635C008|29.00"
	const cash = "CASH|0|demon|05590091|00635C008|2900|"
	send := func(s *NetworkSession, frame string) ([]byte, error) {
		return s.Socket("222.237.78.175", 10020, 0, []byte(frame), 256)
	}
	check := func(s *NetworkSession, frame, want string) {
		t.Helper()
		reply, err := send(s, frame)
		if err != nil || len(reply) < 2 || int(binary.BigEndian.Uint16(reply)) != len(reply)-2 || string(reply[2:]) != want {
			t.Fatalf("%s: %q %v, want %q", frame, reply, err, want)
		}
	}
	check(remote, balance, "SKN_C|0|9999|")
	lose.Store(true)
	if _, err := send(remote, purchase); err == nil {
		t.Fatal("missing simulated transport failure")
	}
	check(remote, purchase, "SKN_U|0|")
	reopened := embedded("0001")
	check(reopened, purchase, "SKN_U|0|") // restore just after a lost confirmation
	check(reopened, balance, "SKN_C|0|9970|")
	check(embedded("0001"), purchase, "SKN_U|0|") // restore before confirming
	check(remote, cash, "SASH")
	check(remote, balance, "SKN_C|0|9941|")
	check(embedded("0002"), balance, "SKN_C|0|9999|")
	if _, err := send(remote, "CKN_U|0|demon|05590091|00635C008|1.00"); err == nil {
		t.Fatal("wrong catalog price accepted")
	}
	check(remote, balance, "SKN_C|0|9941|")
}
