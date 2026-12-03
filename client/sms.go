package client

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	networkd "github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/protocol"
)

// SMSReceiptScope identifies the configured mailbox after PeekSMS negotiates
// the subscriber. It does not contact the service.
func (s *NetworkSession) SMSReceiptScope() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	endpoint, _, _ := strings.Cut(s.handsetURL, "?")
	return endpoint + "\x00" + s.grant.SubscriberNumber()
}

func (s *NetworkSession) smsRequest(action string, query url.Values, payload []byte) (*http.Response, error) {
	grant, _, ok := s.open()
	if !ok {
		return nil, fmt.Errorf("virtual handset is unavailable")
	}
	query.Set("number", grant.SubscriberNumber())
	return s.postRequest("v1/sms/"+action, query, payload)
}

// SendSMS queues the raw payload on a virtual handset. Retrying the same ID
// and contents is safe while queued or within the daemon's receipt history.
func (s *NetworkSession) SendSMS(id, recipient string, payload []byte) error {
	if _, err := networkd.NewGrant(recipient); err != nil {
		return err
	}
	if !protocol.ValidSMSID(id) || len(payload) == 0 || len(payload) > protocol.MaxSMSPayload {
		return fmt.Errorf("invalid virtual SMS ID or payload length")
	}
	resp, err := s.smsRequest("send", url.Values{"id": {id}, "to": {recipient}}, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("virtual SMS send returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// PeekSMS returns the oldest waiting message, or nil when the inbox is empty.
// Repeated calls return that same message until its recipient acknowledges it.
func (s *NetworkSession) PeekSMS() (*protocol.SMSMessage, error) {
	resp, err := s.smsRequest("peek", url.Values{}, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("virtual SMS peek returned HTTP %d", resp.StatusCode)
	}
	id := resp.Header.Get("Aram-Sms-Id")
	sender := resp.Header.Get("Aram-Sms-Sender")
	if _, err := networkd.NewGrant(sender); err != nil || !protocol.ValidSMSID(id) {
		return nil, fmt.Errorf("invalid virtual SMS response metadata")
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxSMSPayload+1))
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 || len(payload) > protocol.MaxSMSPayload {
		return nil, fmt.Errorf("invalid virtual SMS response length")
	}
	return &protocol.SMSMessage{ID: id, Sender: sender, Payload: payload}, nil
}

// AckSMS confirms delivery of the oldest message. Its recipient can retry the
// same acknowledgement after a lost HTTP response or daemon restart.
func (s *NetworkSession) AckSMS(id string) error {
	if !protocol.ValidSMSID(id) {
		return fmt.Errorf("invalid virtual SMS ID")
	}
	resp, err := s.smsRequest("ack", url.Values{"id": {id}}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("virtual SMS acknowledgement returned HTTP %d", resp.StatusCode)
	}
	return nil
}
