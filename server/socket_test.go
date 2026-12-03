package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestVirtualSocketServesModeledTransactionsAndRejectsOtherTraffic(t *testing.T) {
	handler, err := New(filepath.Join(t.TempDir(), "rankings.json"), "0991")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	const route = "/v1/socket?host=222.237.78.175&port=10020&offset=0"
	for _, tc := range []struct {
		name, route, payload string
		status               int
		reply                []byte
	}{
		{"virtual purchase", route, "CKN_U|0|virtualgame|offline|test-item|1.00", 200, []byte("\x00\x08SKN_U|0|")},
		{"unknown command", route, "UNKNOWN|game|item", 422, nil},
		{"empty frame", route, "", 400, nil},
		{"incomplete framed request", "/v1/socket?host=211.110.18.253&port=8501&offset=0", "\x02", 400, nil},
		{"unknown host", "/v1/socket?host=127.0.0.1&port=80&offset=0", "test", 404, nil},
		{"bad parameters", route + "&port=80", "test", 400, nil},
		{"private package endpoint", "/v1/socket?host=211.115.203.17&port=15102&offset=0", "test", 404, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := srv.Client().Post(srv.URL+tc.route, "application/octet-stream", bytes.NewBufferString(tc.payload))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != tc.status || tc.reply != nil && !bytes.Equal(got, tc.reply) {
				t.Fatalf("status=%d reply=%q error=%v", resp.StatusCode, got, err)
			}
		})
	}
	resp, err := srv.Client().Get(srv.URL + route)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET returned %d", resp.StatusCode)
	}
}
