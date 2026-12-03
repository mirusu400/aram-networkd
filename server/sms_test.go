package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
)

func TestSMSEndpointsRejectInvalidRequests(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ranks.json")
	handler, err := New(path, "1")
	if err != nil {
		t.Fatal(err)
	}
	const query = "?number=001&to=002&id=0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "send" + query, "x", 405}, {"POST", "send" + query, "", 400},
		{"POST", "send" + query, strings.Repeat("x", protocol.MaxSMSPayload+1), 413},
		{"POST", "send" + strings.Replace(query, "001", "+12", 1), "x", 400},
		{"POST", "send" + strings.Replace(query, "002", "1234567890123", 1), "x", 400},
		{"POST", "send" + strings.ToUpper(query), "x", 400},
		{"POST", "send" + query + "&to=003", "x", 400},
		{"POST", "peek?number=001&id=1", "", 400}, {"POST", "peek?number=001", "x", 413},
		{"POST", "ack?number=001&id=x", "", 400},
		{"POST", "ack?number=001&id=0123456789abcdef0123456789abcdef", "", 404},
		{"POST", "send" + query, strings.Repeat("x", protocol.MaxSMSPayload), 204},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, "/v1/sms/"+tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Errorf("%s %s (%d bytes): got %d, want %d", tc.method, tc.path, len(tc.body), w.Code, tc.status)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("SMS operation wrote the ranking database")
	}
}

func TestSMSQueueAndReceiptBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.sms.json")
	db := smsDatabase{Version: 1}
	for i := range maxSMSPending {
		msg := smsEntry{ID: fmt.Sprintf("%032x", i), Sender: "7", Recipient: fmt.Sprint(i / maxSMSInbox), Payload: []byte{0xff}}
		db.Pending = append(db.Pending, msg)
	}
	for i := range maxSMSReceipts {
		receipt := smsEntry{ID: fmt.Sprintf("%032x", i+maxSMSPending), Sender: "8", Recipient: "9", Digest: smsDigest([]byte{1})}
		db.Receipts = append(db.Receipts, receipt)
	}
	if err := writeDatabase(path, ".sms-test-*", db); err != nil {
		t.Fatal(err)
	}
	s, err := openSMSStore(path)
	if err != nil {
		t.Fatal(err)
	}
	msg := smsEntry{ID: strings.Repeat("f", 32), Sender: "3", Recipient: "999", Payload: []byte{2}}
	if s.send(msg) != http.StatusTooManyRequests || s.send(db.Pending[0]) != http.StatusNoContent {
		t.Fatal("global queue capacity prevented a retry or allowed an extra message")
	}
	if s.ack("0", db.Pending[0].ID) != http.StatusNoContent {
		t.Fatal("could not acknowledge the oldest pending message")
	}
	msg.Recipient = "1"
	if s.send(msg) != http.StatusTooManyRequests {
		t.Fatal("exceeded per-handset capacity")
	}
	msg.Recipient = "0"
	if s.send(msg) != http.StatusNoContent {
		t.Fatal("queue did not admit a message after space became available")
	}
	s, err = openSMSStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.ack("9", db.Receipts[0].ID) != http.StatusNotFound || s.ack("9", db.Receipts[1].ID) != http.StatusNoContent ||
		s.ack("0", db.Pending[0].ID) != http.StatusNoContent || len(s.receipts) != maxSMSReceipts {
		t.Fatal("rolling receipt history did not preserve its newest acknowledgements")
	}
}

func TestSMSFailedWriteDoesNotDequeueOrOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sms.json")
	s, err := openSMSStore(path)
	if err != nil {
		t.Fatal(err)
	}
	msg := smsEntry{ID: strings.Repeat("a", 32), Sender: "01", Recipient: "02", Payload: []byte{0x80}}
	if s.send(msg) != http.StatusNoContent {
		t.Fatal("message was not stored")
	}
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if s.ack(msg.Recipient, msg.ID) != http.StatusServiceUnavailable {
		t.Fatal("failed acknowledgement reported success")
	}
	newMessage := msg
	newMessage.ID = strings.Repeat("b", 32)
	if s.send(newMessage) != http.StatusServiceUnavailable {
		t.Fatal("failed send reported success")
	}
	head, ok := s.peek(msg.Recipient)
	if !ok || head.ID != msg.ID || len(s.db.Pending) != 1 || len(s.receipts) != 0 {
		t.Fatal("failed write changed queue or receipts")
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	s, err = openSMSStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.ack(msg.Recipient, msg.ID) != http.StatusNoContent {
		t.Fatal("failed to retry acknowledgement after backup recovery")
	}
	unrelated := []byte("[]")
	if err := os.WriteFile(path, unrelated, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openSMSStore(path); err == nil {
		t.Fatal("accepted an unrelated file as the SMS database")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, unrelated) {
		t.Fatal("overwrote an unrecognized database")
	}
}
