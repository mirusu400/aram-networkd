package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/protocol"
)

func TestCarrierUsesHandsetSessionAndRejectsUnknownTransactions(t *testing.T) {
	handler, err := New(filepath.Join(t.TempDir(), "rankings.json"), "0123")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	session, err := client.NewNetworkSession(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ request, want []byte }{
		{[]byte("ENSLGT 0123"), []byte("ENSLGT 0123")},
		{[]byte("MIDAS_TESTPHONE_AUTH 0123"), []byte{15}},
		{[]byte{8, 0, 0, 0, 255, 255, 0x11, 0x27}, []byte{11, 0, 0, 0, 255, 255, 0x12, 0x27, 0, 0, 0}},
	} {
		if got := session.Carrier(test.request); !bytes.Equal(got, test.want) {
			t.Fatalf("carrier reply = %x, want %x", got, test.want)
		}
	}
	for _, test := range []struct {
		method string
		body   []byte
		status int
	}{
		{"POST", []byte("PURCHASE item"), http.StatusNoContent},
		{"POST", []byte{8, 0, 0, 0, 255, 255, 0x99, 0x27}, http.StatusNoContent},
		{"POST", make([]byte, protocol.MaxCarrierPacket+1), http.StatusRequestEntityTooLarge},
		{"GET", nil, http.StatusMethodNotAllowed},
	} {
		req := httptest.NewRequest(test.method, "/v1/carrier", bytes.NewReader(test.body))
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != test.status || (test.status == http.StatusNoContent && resp.Body.Len() != 0) {
			t.Fatalf("status = %d, body = %q, want %d", resp.Code, resp.Body.Bytes(), test.status)
		}
	}
}
