package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
)

const embeddedHost = "embedded.aram.invalid"

// NewEmbeddedSession opens a handset on the supplied in-process ARAM service.
// Its fixed origin keeps mailbox receipt identities stable across restarts.
func NewEmbeddedSession(handler http.Handler, number string) (*NetworkSession, error) {
	if handler == nil {
		return nil, errors.New("embedded virtual network requires a handler")
	}
	session, err := NewNetworkSession("http://"+embeddedHost, number)
	if err != nil {
		return nil, err
	}
	session.client.Transport = embeddedTransport{handler}
	if number == "" {
		// The handler owns the default subscriber. Resolve it here so the UI
		// can display the handset number before a game opens the network.
		if _, _, ok := session.open(); !ok {
			return nil, errors.New("embedded virtual network has no available handset")
		}
	}
	return session, nil
}

type embeddedTransport struct{ handler http.Handler }

func (t embeddedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil {
		defer request.Body.Close()
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	if request.URL.Scheme != "http" || request.URL.Host != embeddedHost || request.URL.User != nil {
		return nil, errors.New("unexpected embedded virtual network origin")
	}
	incoming := request.Clone(request.Context())
	incoming.RequestURI = request.URL.RequestURI()
	incoming.URL.Scheme, incoming.URL.Host = "", ""
	if incoming.Body == nil {
		incoming.Body = http.NoBody
	}
	// Networkd serves bounded messages synchronously. ResponseRecorder preserves
	// net/http's status and header behavior without creating a loopback listener.
	writer := httptest.NewRecorder()
	t.handler.ServeHTTP(writer, incoming)
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	response := writer.Result()
	response.Request = request
	return response, nil
}
