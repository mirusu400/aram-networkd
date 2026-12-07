package server

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mirusu400/aram-networkd/protocol"
)

const maxSocketBytes = 8 << 20

type socketOperation func(kind, number string, frame []byte, limit uint64) ([]byte, int)

// /v1/socket transports complete legacy frames. Wallet-aware clients identify
// a virtual handset and supply an idempotent checkout ID for KOIN purchases.
func serveSocket(w http.ResponseWriter, r *http.Request, wallet *koinStore, exchange socketOperation) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	if len(r.URL.RawQuery) > 256 {
		http.Error(w, "socket query too long", http.StatusBadRequest)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 3 || len(q["host"]) != 1 || len(q["port"]) != 1 || len(q["offset"]) != 1 {
		http.Error(w, "invalid socket destination or stream offset", http.StatusBadRequest)
		return
	}
	host := q.Get("host")
	port, portErr := strconv.ParseUint(q.Get("port"), 10, 16)
	offset, offsetErr := strconv.ParseUint(q.Get("offset"), 10, 64)
	if portErr != nil || port == 0 || offsetErr != nil {
		http.Error(w, "invalid socket port or stream offset", http.StatusBadRequest)
		return
	}
	kind := protocol.SocketEndpoint(host, uint16(port))
	if kind == "" || kind == "funter" {
		// The Funter service serves files mounted privately by the emulator.
		http.Error(w, "unknown server-side socket service", http.StatusNotFound)
		return
	}
	bodyLimit := int64(maxSocketBytes)
	if exchange != nil {
		bodyLimit = maxRequestBody
	}
	if kind == "janggi" {
		bodyLimit = protocol.JanggiPacketLimit
	}
	frame, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "socket request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read socket request", http.StatusBadRequest)
		}
		return
	}
	if exchange != nil {
		limit := uint64(maxSocketBytes)
		if value := r.Header.Get("X-Aram-Reply-Limit"); value != "" {
			limit, err = strconv.ParseUint(value, 10, 64)
			if err != nil {
				http.Error(w, "invalid reply limit", http.StatusBadRequest)
				return
			}
		}
		reply, status := exchange(kind, r.Header.Get("X-Aram-Handset"), frame, limit)
		if status != http.StatusOK {
			http.Error(w, "could not complete game datagram", status)
			return
		}
		writeSocketReply(w, reply)
		return
	}
	if len(frame) == 0 {
		http.Error(w, "empty socket request", http.StatusBadRequest)
		return
	}
	result, err := protocol.ExchangeSocket(host, uint16(port), offset, "", frame, nil, maxSocketBytes, maxSocketBytes)
	if err != nil || result.Consumed != len(frame) {
		http.Error(w, "invalid or incomplete socket request", http.StatusBadRequest)
		return
	}
	if len(result.Response) == 0 {
		http.Error(w, "unsupported socket command", http.StatusUnprocessableEntity)
		return
	}
	if wallet != nil {
		op, _, err := protocol.ParseKOIN(frame)
		if kind != "gpang-billing" || err != nil || op.Product == "" {
			http.Error(w, "invalid KOIN operation", http.StatusBadRequest)
			return
		}
		reply, checkout, status := wallet.exchange(op, r.Header.Get("X-Aram-Handset"), r.Header.Get("X-Aram-Checkout"))
		if status != http.StatusOK {
			http.Error(w, "could not complete KOIN operation", status)
			return
		}
		w.Header().Set("X-Aram-Checkout", checkout)
		result.Response = reply
	}
	writeSocketReply(w, result.Response)
}

func writeSocketReply(w http.ResponseWriter, reply []byte) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(reply)))
	_, _ = w.Write(reply)
}
