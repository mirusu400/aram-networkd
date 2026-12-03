package networkd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestVirtualHandsetProfiles(t *testing.T) {
	handler, err := New(filepath.Join(t.TempDir(), "rankings.json"), "09900000001")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, tc := range []struct {
		method, query string
		status        int
		number        string
	}{
		{"GET", "", 200, "09900000001"},
		{"GET", "?number=0012", 200, "0012"},
		{"GET", "", 200, "09900000001"},
		{"GET", "?number=", 400, ""},
		{"GET", "?number=12x", 400, ""},
		{"GET", "?number=1&number=2", 400, ""},
		{"GET", "?other=1", 400, ""},
		{"POST", "", 405, ""},
	} {
		status, body, err := rankRequest(server.Client(), tc.method, server.URL+"/v1/handset"+tc.query, "")
		if err != nil || status != tc.status || (status == http.StatusOK && body != tc.number) {
			t.Fatalf("%s %s: status=%d body=%q err=%v", tc.method, tc.query, status, body, err)
		}
	}
}
