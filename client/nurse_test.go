package client

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
	"github.com/mirusu400/aram-networkd/server"
)

func TestNurseGiftsSurviveRetriesAndConcurrentCollection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	open := func() http.Handler {
		t.Helper()
		h, err := server.New(path, "0101")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	var lose atomic.Bool
	remoteHandler := open()
	wire := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Aram-Gift-Request") != "" && lose.Swap(false) {
			sink := httptest.NewRecorder()
			remoteHandler.ServeHTTP(sink, r)
			if sink.Code != http.StatusOK {
				t.Errorf("server rejected lost request: %d", sink.Code)
			}
			http.Error(w, "lost reply", http.StatusBadGateway)
			return
		}
		remoteHandler.ServeHTTP(w, r)
	}))
	defer wire.Close()
	remote := func(number string) *NetworkSession {
		s, err := NewNetworkSession(wire.URL, number)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	frame := func(body string) []byte {
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
	}
	send := frame("SG\t01012345678\tnurse2\t0102\t5")
	receive := frame("GG\t01012345678\tnurse2")
	const host = "222.237.78.175"
	check := func(s *NetworkSession, request, want []byte) {
		t.Helper()
		got, err := s.Socket(host, 40250, 0, request, 128)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("reply=%q want=%q err=%v", got, want, err)
		}
	}
	out, in := remote("0101"), remote("0102")
	lose.Store(true)
	if _, err := out.Socket(host, 40250, 0, send, 128); err == nil {
		t.Fatal("expected lost send acknowledgement")
	}
	check(out, send, protocol.NurseGiftSent(5))
	if _, err := in.Socket(host, 40250, 0, receive, 2); err == nil {
		t.Fatal("tiny reply limit consumed gift")
	}
	lose.Store(true)
	if _, err := in.Socket(host, 40250, 0, receive, 128); err == nil {
		t.Fatal("expected lost collection acknowledgement")
	}
	check(in, receive, protocol.NurseGiftReply("0101", 5))
	check(in, receive, protocol.NurseGiftReply("", 0))
	check(out, send, protocol.NurseGiftSent(5)) // intentional second identical transfer
	reopened := open()
	const readers = 5
	results := make(chan []byte, readers)
	for range readers {
		s, err := NewEmbeddedSession(reopened, "0102")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			reply, err := s.Socket(host, 40250, 0, receive, 128)
			if err != nil {
				t.Error(err)
			}
			results <- reply
		}()
	}
	taken := 0
	for range readers {
		switch got := <-results; {
		case bytes.Equal(got, protocol.NurseGiftReply("0101", 5)):
			taken++
		case bytes.Equal(got, protocol.NurseGiftReply("", 0)):
		default:
			t.Fatalf("unexpected gift %x", got)
		}
	}
	if taken != 1 {
		t.Fatalf("one transfer reached %d readers", taken)
	}
}
