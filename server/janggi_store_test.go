package server

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/protocol"
)

func TestJanggiHandsetPollSurvivesFailedDeliveryAndReopen(t *testing.T) {
	db := filepath.Join(t.TempDir(), "network.json")
	want := protocol.JanggiCommandReply(0x62, 0, []byte("test event"))
	initial := janggiDatabase{Version: 1, janggiState: janggiState{
		NextID:  1,
		Players: map[string]*janggiPlayer{"101": {ID: 1, Name: []byte("One"), Pending: [][]byte{want}}},
		Rooms:   map[uint32]*janggiRoom{},
	}}
	if err := writeDatabase(db+".janggi.json", ".aram-janggi-*.json", initial); err != nil {
		t.Fatal(err)
	}
	open := func(number string) *client.NetworkSession {
		t.Helper()
		handler, err := New(db, number)
		if err != nil {
			t.Fatal(err)
		}
		endpoint := httptest.NewServer(handler)
		t.Cleanup(endpoint.Close)
		session, err := client.NewNetworkSession(endpoint.URL, number)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	const host = "MOJESS.COM."
	other := open("102")
	if reply, err := other.Socket(host, 2000, 0, nil, 492); err != nil || len(reply) != 0 {
		t.Fatalf("other handset received %x, %v", reply, err)
	}
	owner := open("101")
	if _, err := owner.Socket(host, 2000, 0, nil, uint64(len(want)-1)); err == nil {
		t.Fatal("an undersized receiver consumed a pending event")
	}
	reopened := open("101")
	if reply, err := reopened.Socket(host, 2000, 0, nil, 492); err != nil || !bytes.Equal(reply, want) {
		t.Fatalf("reopened handset received %x, %v", reply, err)
	}
	if reply, err := reopened.Socket(host, 2000, 0, nil, 492); err != nil || len(reply) != 0 {
		t.Fatalf("event delivered a second time: %x, %v", reply, err)
	}
}
