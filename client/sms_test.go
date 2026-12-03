package client

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
	"github.com/mirusu400/aram-networkd/server"
)

func TestTwoHandsetsExchangeSMSAcrossRestarts(t *testing.T) {
	db := filepath.Join(t.TempDir(), "ranking.json")
	const aliceNumber, bobNumber = "00123", "00234"
	const a, b = "00000000000000000000000000000001", "00000000000000000000000000000002"
	payload := []byte{0, 0xb0, 0xa1, 0xff}
	start := func() (*httptest.Server, *NetworkSession, *NetworkSession) {
		t.Helper()
		handler, err := server.New(db, aliceNumber)
		if err != nil {
			t.Fatal(err)
		}
		host := httptest.NewServer(handler)
		t.Cleanup(host.Close)
		// Alice negotiates the daemon's default number. Bob chooses his own.
		alice, err := NewNetworkSession(host.URL, "")
		if err != nil {
			t.Fatal(err)
		}
		bob, err := NewNetworkSession(host.URL, bobNumber)
		if err != nil {
			t.Fatal(err)
		}
		return host, alice, bob
	}
	check := func(s *NetworkSession, id, from string, body []byte) {
		t.Helper()
		msg, err := s.PeekSMS()
		if err != nil {
			t.Fatal(err)
		}
		if id == "" && msg == nil {
			return
		}
		if msg == nil || msg.ID != id || msg.Sender != from || !bytes.Equal(msg.Payload, body) {
			t.Fatalf("peek = %+v, expected %s from %s with %x", msg, id, from, body)
		}
	}
	host, alice, bob := start()
	check(bob, "", "", nil)
	results := make(chan error, 8)
	for range cap(results) {
		go func() { results <- alice.SendSMS(a, bobNumber, payload) }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := alice.SendSMS(b, bobNumber, []byte("second")); err != nil {
		t.Fatal(err)
	}
	if err := alice.SendSMS(a, bobNumber, payload); err != nil {
		t.Fatal(err)
	}
	check(alice, "", "", nil)
	check(bob, a, aliceNumber, payload)
	check(bob, a, aliceNumber, payload)
	if bob.AckSMS(b) == nil || alice.AckSMS(a) == nil || bob.SendSMS(a, aliceNumber, payload) == nil {
		t.Fatal("out-of-order acknowledgement, wrong recipient or duplicate ID was accepted")
	}
	host.Close()
	host, alice, bob = start()
	check(bob, a, aliceNumber, payload)
	if err := bob.AckSMS(a); err != nil {
		t.Fatal(err)
	}
	host.Close()
	_, alice, bob = start()
	if err := bob.AckSMS(a); err != nil {
		t.Fatal(err)
	}
	if err := alice.SendSMS(a, bobNumber, payload); err != nil {
		t.Fatal(err)
	}
	if alice.SendSMS(a, bobNumber, []byte("changed")) == nil || alice.SendSMS(a, aliceNumber, payload) == nil {
		t.Fatal("receipt allowed changed contents")
	}
	check(bob, b, aliceNumber, []byte("second"))
	if err := bob.AckSMS(b); err != nil {
		t.Fatal(err)
	}
	check(bob, "", "", nil)
	const reply = "00000000000000000000000000000003"
	if err := bob.SendSMS(reply, aliceNumber, []byte("OK")); err != nil {
		t.Fatal(err)
	}
	check(alice, reply, bobNumber, []byte("OK"))
}

func TestSMSClientRejectsInvalidInputsAndReplies(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	var requests atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/v1/handset" {
			fmt.Fprint(w, "17")
			return
		}
		w.Header().Set("Aram-Sms-Id", id)
		w.Header().Set("Aram-Sms-Sender", "17")
		fmt.Fprint(w, strings.Repeat("a", protocol.MaxSMSPayload+1))
	}))
	defer host.Close()
	handset, err := NewNetworkSession(host.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, number string
		payload    []byte
	}{
		{strings.ToUpper(id), "1", []byte("ok")}, {id[:31], "1", []byte("ok")},
		{id, "1", nil}, {id, "1", make([]byte, protocol.MaxSMSPayload+1)},
		{id, "1234567890123", []byte("ok")}, {id, "+123", []byte("ok")},
	} {
		if err := handset.SendSMS(tc.id, tc.number, tc.payload); err == nil {
			t.Fatalf("accepted invalid message for %q", tc.number)
		}
	}
	if handset.AckSMS("x") == nil || requests.Load() != 0 {
		t.Fatal("invalid inputs opened a network session")
	}
	if _, err := handset.PeekSMS(); err == nil {
		t.Fatal("accepted oversized SMS from server")
	}
}
