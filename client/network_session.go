package client

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

// NetworkSession opens a virtual handset on first use. Its identity is fixed
// for this factory, so carrier polls and rewinds don't repeatedly contact the host.
type NetworkSession struct {
	server     string
	handsetURL string
	client     *http.Client
	number     atomic.Value // last known subscriber number (string)

	mu         sync.Mutex
	grant      networkd.Grant
	exchange   protocol.RankingExchange
	retryAfter time.Time

	checkoutMu     sync.Mutex
	giftRetry      socketRetry
	warehouseRetry socketRetry
	checkouts      map[string]string // most recent balance check for each of the seven GPANG KOIN products
}

// A lost reply may be retried independently for each service.
type socketRetry struct {
	mu    sync.Mutex
	frame [32]byte
	id    string
}

func NewNetworkSession(server, number string) (*NetworkSession, error) {
	base, err := serviceBaseURL(server)
	if err != nil {
		return nil, err
	}
	endpoint := base.JoinPath("v1", "handset")
	if number != "" {
		if _, err := networkd.NewGrant(number); err != nil {
			return nil, err
		}
		endpoint.RawQuery = url.Values{"number": {number}}.Encode()
	}
	session := &NetworkSession{
		server: server, handsetURL: endpoint.String(),
		client: newNetworkHTTPClient(),
	}
	session.number.Store(number)
	return session, nil
}

// HandsetNumber returns the negotiated subscriber number, or the explicitly
// requested number while a remote carrier handshake is pending.
func (s *NetworkSession) HandsetNumber() string {
	number, _ := s.number.Load().(string)
	return number
}

func newNetworkHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *NetworkSession) open() (networkd.Grant, protocol.RankingExchange, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exchange != nil {
		return s.grant, s.exchange, true
	}
	if time.Now().Before(s.retryAfter) {
		return networkd.Grant{}, nil, false
	}
	grant, err := s.fetchHandset()
	if err == nil {
		s.exchange, err = newRankingExchange(s.server, grant.SubscriberNumber(), s.client)
	}
	if err != nil {
		s.retryAfter = time.Now().Add(time.Second)
		return networkd.Grant{}, nil, false
	}
	s.grant = grant
	s.number.Store(grant.SubscriberNumber())
	return grant, s.exchange, true
}

func (s *NetworkSession) fetchHandset() (networkd.Grant, error) {
	req, err := http.NewRequest(http.MethodGet, s.handsetURL, nil)
	if err != nil {
		return networkd.Grant{}, err
	}
	setRouteFetchPolicy(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return networkd.Grant{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return networkd.Grant{}, fmt.Errorf("virtual handset returned HTTP %d", resp.StatusCode)
	}
	number, err := io.ReadAll(io.LimitReader(resp.Body, 13))
	if err != nil {
		return networkd.Grant{}, err
	}
	return networkd.NewGrant(string(number))
}

func (s *NetworkSession) Handle(call networkd.Call, memory networkd.Memory) (uint32, bool) {
	if !call.IsCarrierRequest() {
		return 0, false
	}
	grant, _, ok := s.open()
	if !ok {
		return ^uint32(0), true
	}
	return grant.Handle(call, memory)
}

func (s *NetworkSession) Complete(call networkd.Call) *networkd.Completion {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exchange == nil {
		return nil
	}
	return s.grant.Complete(call)
}

func (s *NetworkSession) Ranking(method, rawURL string, body []byte) (int32, []byte) {
	if !protocol.IsLocalHTTPURL(rawURL) {
		return http.StatusNotFound, nil
	}
	_, exchange, ok := s.open()
	if !ok {
		return http.StatusServiceUnavailable, nil
	}
	return exchange(method, rawURL, body)
}

// exchangeRequest sends a bounded caller-owned payload to the configured
// virtual network after verifying the handset profile. Callers close the body.
func (s *NetworkSession) exchangeRequest(path string, query url.Values, payload []byte) (*http.Response, error) {
	if _, _, ok := s.open(); !ok {
		return nil, fmt.Errorf("virtual handset is unavailable")
	}
	return s.postRequest(path, query, payload)
}

func (s *NetworkSession) postRequest(path string, query url.Values, payload []byte) (*http.Response, error) {
	return s.postWithHeaders(path, query, payload, nil)
}

func (s *NetworkSession) postWithHeaders(path string, query url.Values, payload []byte, headers http.Header) (*http.Response, error) {
	base, err := serviceBaseURL(s.server)
	if err != nil {
		return nil, err
	}
	endpoint := base.JoinPath(path)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if headers != nil {
		req.Header = headers
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	setRouteFetchPolicy(req)
	return s.client.Do(req)
}

// Socket sends a complete request to a modeled game service on the configured
// networkd. The legacy address selects a protocol and is never dialed.
func (s *NetworkSession) Socket(host string, port uint16, prior uint64, frame []byte, maxReply uint64) ([]byte, error) {
	const limit = 8 << 20
	kind := protocol.SocketEndpoint(host, port)
	if kind == "" || kind == "funter" || (len(frame) == 0 && kind != "janggi") || len(frame) > limit {
		return nil, fmt.Errorf("unsupported virtual socket request")
	}
	query := url.Values{
		"host":   {host},
		"port":   {strconv.FormatUint(uint64(port), 10)},
		"offset": {strconv.FormatUint(prior, 10)},
	}
	grant, _, ok := s.open()
	if !ok {
		return nil, fmt.Errorf("virtual handset is unavailable")
	}
	var headers http.Header
	var op protocol.KOINRequest
	if kind == "janggi" || kind == protocol.HeroService || kind == protocol.NurseGifts || protocol.BREWRankingService(host, port) != "" {
		headers = make(http.Header)
		headers.Set("X-Aram-Handset", grant.SubscriberNumber())
		headers.Set("X-Aram-Reply-Limit", strconv.FormatUint(maxReply, 10))
	}
	var retry *socketRetry
	var requestHeader string
	switch {
	case kind == protocol.NurseGifts:
		retry, requestHeader = &s.giftRetry, "X-Aram-Gift-Request"
	case kind == protocol.HeroService && protocol.HeroWarehouseMutation(frame):
		retry, requestHeader = &s.warehouseRetry, "X-Aram-Warehouse-Request"
	}
	if retry != nil {
		retry.mu.Lock()
		defer retry.mu.Unlock()
		hash := sha256.Sum256(frame)
		if retry.id == "" || retry.frame != hash {
			var id [16]byte
			rand.Read(id[:])
			retry.id, retry.frame = hex.EncodeToString(id[:]), hash
		}
		headers.Set(requestHeader, retry.id)
	}
	if kind == "gpang-billing" && prior == 0 {
		var err error
		var partial bool
		op, partial, err = protocol.ParseKOIN(frame)
		if err != nil || partial {
			return nil, fmt.Errorf("invalid or incomplete KOIN request")
		}
		if op.Product != "" {
			// A checkout in the game starts with a balance check. Keep its ID
			// through lost replies and repeated confirmations; checking again
			// opens a new checkout even when buying the same product.
			s.checkoutMu.Lock()
			defer s.checkoutMu.Unlock()
			headers = make(http.Header)
			headers.Set("X-Aram-Handset", grant.SubscriberNumber())
			if op.Purchase {
				headers.Set("X-Aram-Checkout", s.checkouts[op.Product])
			}
		}
	}
	resp, err := s.postWithHeaders("v1/socket", query, frame, headers)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("virtual socket returned HTTP %d", resp.StatusCode)
	}
	limitReply := min(uint64(limit), maxReply)
	reply, err := io.ReadAll(io.LimitReader(resp.Body, int64(limitReply)+1))
	if err != nil {
		return nil, err
	}
	if (len(reply) == 0 && kind != "janggi" && kind != protocol.KafraRanking) || uint64(len(reply)) > limitReply {
		return nil, fmt.Errorf("invalid virtual socket response length %d", len(reply))
	}
	if op.Product != "" && !op.Purchase {
		id := resp.Header.Get("X-Aram-Checkout")
		if id != "" && !protocol.ValidRequestID(id) {
			return nil, fmt.Errorf("invalid KOIN checkout ID")
		}
		if s.checkouts == nil {
			s.checkouts = make(map[string]string)
		}
		s.checkouts[op.Product] = id
	}
	if retry != nil {
		retry.id = ""
	}
	return reply, nil
}
