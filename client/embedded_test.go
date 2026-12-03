package client

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/server"
)

func TestEmbeddedHandsetsPersistRankingsAndSMSWithoutDialing(t *testing.T) {
	var dials atomic.Int32
	previous := http.DefaultTransport
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("embedded session attempted a network connection")
	}}
	t.Cleanup(func() { http.DefaultTransport = previous })

	const alice = "01100000001"
	const bob = "01100000002"
	database := filepath.Join(t.TempDir(), "rankings.json")
	start := func() (*NetworkSession, *NetworkSession) {
		t.Helper()
		handler, err := server.New(database, alice)
		if err != nil {
			t.Fatal(err)
		}
		a, err := NewEmbeddedSession(handler, "")
		if err != nil {
			t.Fatal(err)
		}
		b, err := NewEmbeddedSession(handler, bob)
		if err != nil {
			t.Fatal(err)
		}
		return a, b
	}
	a, b := start()
	if a.HandsetNumber() != alice || b.HandsetNumber() != bob {
		t.Fatalf("embedded numbers before guest traffic = %q, %q", a.HandsetNumber(), b.HandsetNumber())
	}
	call := networkd.Call{Ordinal: 238}
	if value, handled := a.Handle(call, nil); value != 0 || !handled || a.Complete(call) == nil {
		t.Fatal("embedded handset negotiation failed")
	}
	if got := a.Carrier([]byte("ENSLGT 0123")); string(got) != "ENSLGT 0123" {
		t.Fatalf("carrier reply = %x", got)
	}
	got, err := a.Socket("211.110.18.253", 8501, 0, []byte{2, 0, 0xf8, 0x2a}, 32)
	if err != nil || !bytes.Equal(got, []byte{3, 0, 0xf9, 0x2a, 0}) {
		t.Fatalf("socket response = %x, %v", got, err)
	}
	const game = "http://wrs.welus.com/game/"
	if code, body := a.Ranking("POST", game+"updaterank.asp", []byte("gamename=welusia&order=a&phonenumber=77&score=2700")); code != 200 || !strings.HasSuffix(string(body), "\r\n\r\n0") {
		t.Fatalf("ranking update = %d %q", code, body)
	}
	const id = "00000000000000000000000000000001"
	payload := []byte{0, 0xb0, 0xa1, 0xff}
	if err := a.SendSMS(id, bob, payload); err != nil {
		t.Fatal(err)
	}
	read := func(b *NetworkSession) {
		t.Helper()
		msg, err := b.PeekSMS()
		if err != nil || msg == nil || msg.Sender != alice || msg.ID != id || !bytes.Equal(msg.Payload, payload) {
			t.Fatalf("SMS = %+v, %v", msg, err)
		}
	}
	read(b)
	if a.HandsetNumber() != alice || b.HandsetNumber() != bob {
		t.Fatalf("embedded numbers after negotiation = %q, %q", a.HandsetNumber(), b.HandsetNumber())
	}
	before := b.SMSReceiptScope()
	_, b = start()
	read(b)
	if before != b.SMSReceiptScope() || b.SMSReceiptScope() == a.SMSReceiptScope() {
		t.Fatal("mailbox receipt scope changed across restart or collided with another subscriber")
	}
	if err := b.AckSMS(id); err != nil {
		t.Fatal(err)
	}
	if code, body := b.Ranking("POST", game+"viewrank.asp", []byte("gamename=welusia&order=a&phonenumber=77&count=1")); code != 200 || !strings.Contains(string(body), alice+"|2700") {
		t.Fatalf("restored ranking = %d %q", code, body)
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("network dial attempts = %d", n)
	}
}

func TestHandsetNumberDoesNotWaitForRemoteNegotiation(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-finish
		_, _ = w.Write([]byte("00321"))
	}))
	defer host.Close()
	defer close(finish)
	requested, err := NewNetworkSession(host.URL, "0123")
	if err != nil || requested.HandsetNumber() != "0123" {
		t.Fatalf("requested number unavailable, err=%v", err)
	}
	remote, err := NewNetworkSession(host.URL, "")
	if err != nil || remote.HandsetNumber() != "" {
		t.Fatalf("unknown remote default, err=%v", err)
	}
	done := make(chan bool, 1)
	go func() { _, _, ok := remote.open(); done <- ok }()
	<-started
	number := make(chan string, 1)
	go func() { number <- remote.HandsetNumber() }()
	select {
	case n := <-number:
		if n != "" {
			t.Fatalf("unexpected pending number %q", n)
		}
	case <-time.After(time.Second):
		t.Fatal("UI lookup waited for the remote handshake")
	}
	finish <- struct{}{}
	if !<-done || remote.HandsetNumber() != "00321" {
		t.Fatal("negotiated remote default unavailable")
	}
}

func TestEmbeddedSessionRejectsRedirectsAndForeignOrigins(t *testing.T) {
	if _, err := NewEmbeddedSession(nil, "123"); err == nil {
		t.Fatal("accepted a missing handler")
	}
	calls := 0
	s, err := NewEmbeddedSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Host != embeddedHost || r.RequestURI != "/v1/handset?number=123" || r.URL.IsAbs() {
			t.Fatalf("invalid server request: host=%q URI=%q URL=%s", r.Host, r.RequestURI, r.URL)
		}
		http.Redirect(w, r, "https://outside.invalid/resource", http.StatusFound)
	}), "123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PeekSMS(); err == nil || calls != 1 {
		t.Fatalf("redirect handling err=%v calls=%d", err, calls)
	}
	if _, err := s.client.Get("https://outside.invalid/resource"); err == nil || calls != 1 {
		t.Fatalf("foreign-origin handling err=%v calls=%d", err, calls)
	}
}
