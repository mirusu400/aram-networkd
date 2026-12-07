package server

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
)

func heroPacket(op byte, data ...byte) []byte {
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(data)+5))
	return append(append(packet, op), data...)
}

func TestHeroWarehouseTransactions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warehouse.json")
	store, err := openHeroStore(path)
	if err != nil {
		t.Fatal(err)
	}
	call := func(number string, id int, frame []byte, budget int, status int) []byte {
		t.Helper()
		reply, got := store.exchange(protocol.HeroService, number, fmt.Sprintf("%032x", id), frame, uint64(budget))
		if got != status {
			t.Fatalf("op %x status %d, want %d", frame, got, status)
		}
		if got != http.StatusOK {
			return nil
		}
		if len(reply) < 53 || binary.BigEndian.Uint32(reply[40:]) != uint32(len(reply)-48) || !bytes.Equal(reply[40:44], reply[48:52]) {
			t.Fatalf("bad KTF reply %x", reply)
		}
		return reply[52:]
	}
	const owner = "0100123"
	var item protocol.HeroItem
	item[1], item[2], item[9], item[10] = 3, 1, 7, 12
	deposit := heroPacket(0x29, item[:]...)
	list := heroPacket(0x2b, 0, 0, 0, 0)
	take := heroPacket(0x2a, 0, 0, 0, 1)
	call(owner, 1, deposit, 55, http.StatusUnprocessableEntity)
	if got := call(owner, 0, list, 1000, http.StatusOK); len(got) != 5 {
		t.Fatalf("short response budget changed warehouse: %x", got)
	}
	success := call(owner, 1, deposit, 1000, http.StatusOK)
	if !bytes.Equal(success, []byte{0x29, 1, 0, 0, 0, 1}) {
		t.Fatalf("deposit ack %x", success)
	}
	store, err = openHeroStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := call(owner, 1, deposit, 1000, http.StatusOK); !bytes.Equal(got, success) {
		t.Fatalf("lost reply changed: %x", got)
	}
	call(owner, 1, take, 1000, http.StatusConflict)
	if got := call("0100321", 2, take, 1000, http.StatusOK); !bytes.Equal(got, []byte{0x2a, 0}) {
		t.Fatalf("unowned claim: %x", got)
	}
	gold := heroPacket(0x22, 0, 0, 0, 1, 44)
	call(owner, 2, gold, 1000, http.StatusOK)
	call(owner, 2, gold, 1000, http.StatusOK)
	row := call(owner, 0, list, 1000, http.StatusOK)
	if len(row) != 36 || row[10] != 12 || row[11] != 7 || binary.BigEndian.Uint32(row[24:]) != 1 || binary.BigEndian.Uint32(row[32:]) != 300 {
		t.Fatalf("listed warehouse %x", row)
	}
	call(owner, 3, heroPacket(0x22, 1, 0, 0, 1, 45), 1000, http.StatusBadRequest)
	call(owner, 3, heroPacket(0x22, 1, 0, 0, 1, 44), 1000, http.StatusOK)
	claim := call(owner, 4, take, 1000, http.StatusOK)
	if !bytes.Equal(claim, []byte{0x2a, 1}) || !bytes.Equal(call(owner, 4, take, 1000, http.StatusOK), claim) {
		t.Fatal("lost the claim receipt")
	}
	if got := call(owner, 5, take, 1000, http.StatusOK); !bytes.Equal(got, []byte{0x2a, 0}) {
		t.Fatalf("claimed row twice: %x", got)
	}
	if got := call(owner, 0, list, 1000, http.StatusOK); !bytes.Equal(got, []byte{0x2b, 0, 0, 0, 0}) {
		t.Fatalf("final contents %x", got)
	}
	for i := range 10 {
		call(owner, 10+i, deposit, 1000, http.StatusOK)
	}
	if got := call(owner, 21, deposit, 1000, http.StatusOK); !bytes.Equal(got, []byte{0x29, 0}) {
		t.Fatalf("full warehouse ack %x", got)
	}
	if got := call(owner, 0, list, 1000, http.StatusOK); len(got) != 315 {
		t.Fatalf("full warehouse listed %d bytes", len(got))
	}
}

func TestHeroDatagramValidation(t *testing.T) {
	var account protocol.HeroAccount
	formation := bytes.Repeat([]byte{0xff}, 18)
	for _, tc := range []struct {
		number string
		frame  []byte
	}{
		{"10x", heroPacket(0x1e)}, {"1", []byte{0, 0, 0, 6, 0x1e}},
		{"1", heroPacket(0x1f, append(formation[:17:17], 30)...)},
		{"1", heroPacket(0x29, bytes.Repeat([]byte{0xff}, 31)...)},
		{"1", heroPacket(0x21)}, {"1", heroPacket(0x22, 0, 0, 0, 0, 0)},
	} {
		if _, _, err := protocol.HeroExchange(account, tc.number, tc.frame); err == nil {
			t.Fatalf("accepted %x for %s", tc.frame, tc.number)
		}
	}
}
