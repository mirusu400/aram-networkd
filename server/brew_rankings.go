package server

import (
	"errors"
	"net/http"
	"slices"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

func (s *rankingServer) brewExchange(service, number string, frame []byte, limit uint64) ([]byte, int) {
	if _, err := networkd.NewGrant(number); err != nil || number == "" {
		return nil, http.StatusBadRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next, reply, err := protocol.ResolveBREWRanking(s.entries, service, number, frame)
	if errors.Is(err, protocol.ErrQuota) {
		return nil, http.StatusUnprocessableEntity
	}
	if err != nil {
		return nil, http.StatusBadRequest
	}
	if uint64(len(reply)) > limit {
		return nil, http.StatusUnprocessableEntity
	}
	if !slices.Equal(next, s.entries) {
		if err := s.persist(next); err != nil {
			return nil, http.StatusServiceUnavailable
		}
		s.entries = next
	}
	return reply, http.StatusOK
}
