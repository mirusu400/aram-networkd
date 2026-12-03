//go:build windows || linux || darwin

package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mirusu400/aram-networkd/internal/filelock"
)

func TestSharedStoresHaveIndependentLocksAndBoundedWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ranks.json")
	handler, err := NewShared(path, "0001")
	if err != nil {
		t.Fatal(err)
	}
	ranks, err := filelock.Try(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer ranks.Close()
	// Native daemon New and embedded NewShared wait on the same lock. A
	// suspended peer cannot block startup indefinitely.
	start := time.Now()
	if _, err := New(path, "0002"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("startup lock wait = %s, %v", time.Since(start), err)
	}
	request := func(method, path, payload string, status int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		ctx, cancel := context.WithTimeout(r.Context(), 100*time.Millisecond)
		defer cancel()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r.WithContext(ctx))
		if w.Code != status {
			t.Fatalf("%s = %d, want %d", path, w.Code, status)
		}
	}
	request("POST", "/v1/sms/peek?number=0001", "", 204)
	request("POST", "/v1/wrs.welus.com/game/updaterank.asp", "", 503)
	sms, err := filelock.Try(path + ".sms.json.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer sms.Close()
	request("GET", "/v1/handset", "", 200)
	request("GET", "/v1/carrier", "", 405)
	request("GET", "/v1/socket", "", 405)
	request("GET", "/unknown", "", 404)
	request("POST", "/v1/sms/peek?number=0001", "", 503)
}
