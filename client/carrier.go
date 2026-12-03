package client

import (
	"io"
	"net/http"

	"github.com/mirusu400/aram-networkd/protocol"
)

// Carrier sends a recognized WIPI handset packet to the configured Networkd.
// An unavailable service leaves the guest waiting for a reply.
func (s *NetworkSession) Carrier(request []byte) []byte {
	if !protocol.IsLGTCarrierRequest(request) {
		return nil
	}
	resp, err := s.exchangeRequest("v1/carrier", nil, request)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	reply, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxCarrierPacket+1))
	if err != nil || len(reply) > protocol.MaxCarrierPacket {
		return nil
	}
	return reply
}
