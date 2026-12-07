package server

import (
	"encoding/binary"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-networkd/client"
)

func TestBREWRankingsPersistAcrossHandsets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	open := func(number string) *client.NetworkSession {
		t.Helper()
		handler, err := New(path, number)
		if err != nil {
			t.Fatal(err)
		}
		host := httptest.NewServer(handler)
		t.Cleanup(host.Close)
		c, err := client.NewNetworkSession(host.URL, number)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := open("0991001"), open("0991002")
	request := func(c *client.NetworkSession, host string, port uint16, frame []byte) []byte {
		t.Helper()
		reply, err := c.Socket(host, port, 0, frame, 512)
		if err != nil {
			t.Fatal(err)
		}
		if len(reply) < 48 || int(binary.BigEndian.Uint32(reply[40:])) != len(reply)-48 {
			t.Fatalf("invalid envelope %x", reply)
		}
		return reply[48:]
	}
	le, be := binary.LittleEndian, binary.BigEndian
	kart := func(c *client.NetworkSession, points uint32) (uint32, uint32) {
		t.Helper()
		frame := make([]byte, 20)
		le.PutUint32(frame, 4)
		le.PutUint16(frame[12:], 100)
		le.PutUint32(frame[15:], points)
		reply := request(c, "BREW12.ENTAZ.COM.", 15701, frame)
		if len(reply) != 48 || le.Uint32(reply) != 1004 || le.Uint32(reply[4:]) != 28 {
			t.Fatalf("bad rider record %x", reply)
		}
		return le.Uint32(reply[20:]), le.Uint32(reply[24:])
	}
	kart(a, 257)
	kart(b, 0x12345)
	if points, rank := kart(open("0991001"), 5); points != 257 || rank != 2 {
		t.Fatalf("rider got %d RP, rank %d", points, rank)
	}

	thief := func(c *client.NetworkSession, score byte) uint32 {
		t.Helper()
		f := []byte{'a', 0, 0, 10, 0x21, 0x4e, 0, 0, score, 0, 0, 0, 0, 5, 0, 0}
		for _, v := range f[4:14] {
			f[14] += v
		}
		reply := request(c, "ragmoranking.granking.com", 9798, f)
		if len(reply) != 8 {
			t.Fatalf("bad thief reply %x", reply)
		}
		return be.Uint32(reply[4:])
	}
	thief(a, 4)
	thief(b, 7)
	if rank := thief(a, 3); rank != 2 {
		t.Fatalf("thief rank %d", rank)
	}

	const host = "rank016.granking.com"
	if reply, err := a.Socket(host, 7071, 0, []byte{255, 0, 0, 0}, 0); err != nil || len(reply) != 0 {
		t.Fatalf("association %x %v", reply, err)
	}
	if reply := request(a, host, 7071, []byte{0, 0, 0, 0}); len(reply) != 4 {
		t.Fatalf("unranked reply %x", reply)
	}
	if reply := request(a, host, 7071, []byte{3, 0, 0, 0}); len(reply) != 8 || reply[0] != 3 || be.Uint32(reply[4:]) != 0 {
		t.Fatalf("virtual carrier fee %x", reply)
	}
	submit := []byte{1, 0, 0, 8, 0, 0, 0, 7, 0, 0, 0, 2, 9}
	if _, err := a.Socket(host, 7071, 0, submit, 10); err == nil {
		t.Fatal("accepted undersized receiver")
	}
	if reply := request(a, host, 7071, []byte{0, 0, 0, 0}); len(reply) != 4 {
		t.Fatal("failed exchange mutated the board")
	}
	if reply := request(a, host, 7071, submit); len(reply) != 8 || be.Uint32(reply[4:]) != 1 {
		t.Fatalf("submit %x", reply)
	}
	if reply := request(open("0991001"), host, 7071, []byte{0, 0, 0, 0}); len(reply) != 8 || be.Uint32(reply[4:]) != 1 {
		t.Fatalf("lookup %x", reply)
	}
	submit[12]++
	if _, err := a.Socket(host, 7071, 0, submit, 512); err == nil {
		t.Fatal("accepted bad score checksum")
	}
	if reply := request(a, host, 7071, []byte{2, 0, 0, 4, 0, 0, 0, 1, 1}); len(reply) != 27 || be.Uint32(reply[4:]) != 1 || be.Uint32(reply[8:]) != 7 || string(reply[23:27]) != "1001" {
		t.Fatalf("nearby standings %x", reply)
	}
}
