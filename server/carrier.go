package server

import (
	"errors"
	"io"
	"net/http"

	"github.com/mirusu400/aram-networkd/protocol"
)

func serveCarrier(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "unexpected carrier query", http.StatusBadRequest)
		return
	}
	request, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxCarrierPacket))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "carrier request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid carrier request", http.StatusBadRequest)
		}
		return
	}
	reply := protocol.LGTCarrierReply(request)
	w.Header().Set("Cache-Control", "no-store")
	if len(reply) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(reply)
}
