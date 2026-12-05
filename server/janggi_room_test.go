package server

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestJanggiTwoPlayersShareRoomBoardAndRank(t *testing.T) {
	s := &janggiState{Players: map[string]*janggiPlayer{}, Rooms: map[uint32]*janggiRoom{}}
	a, b := "01012340001", "01012340002"
	exchange := func(number string, cmd byte, data []byte, expected byte) []byte {
		t.Helper()
		reply, err := s.command(number, cmd, data)
		if err != nil || !s.valid() || len(reply) < 56 || reply[52] != expected || reply[53] != 0 {
			t.Fatalf("command %x response %x, error %v, valid %v", cmd, reply, err, s.valid())
		}
		return reply[56:]
	}
	for _, p := range []string{a, b} {
		exchange(p, 0, make([]byte, 24), 0x40)
	}
	room := exchange(a, 0x10, []byte{1, 1, 0, 0, 132, 3, 30, 0}, 0x54)
	id := binary.LittleEndian.Uint32(room)
	list := exchange(b, 0x21, []byte{0x42, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0x61)
	if list[1] != 1 || binary.LittleEndian.Uint32(list[16:]) != id {
		t.Fatalf("room list %x", list)
	}
	join := []byte{0, 0, 0, 0, 1, 0, 0, 0}
	binary.LittleEndian.PutUint32(join, id)
	exchange(b, 0x11, join, 0x54)
	if len(s.Players[a].Pending) != 1 || s.Players[a].Pending[0][52] != 0x54 {
		t.Fatal("owner did not receive peer join")
	}
	exchange(a, 0x12, []byte{1, 1, 0, 0}, 0x54)
	setup := exchange(b, 0x12, []byte{2, 1, 0, 0}, 0x55)
	if len(setup) != 116 || !s.Rooms[id].Started || s.Players[a].Pending[1][52] != 0x55 || len(s.Players[b].Pending) != 1 {
		t.Fatal("ready events did not start both boards")
	}
	for _, n := range []string{a, b} {
		s.Players[n].Pending = nil
	}
	refused, err := s.command(b, 0x19, []byte{0x11, 0, 0x46, 0x45})
	if err != nil || refused[53] == 0 || s.Rooms[id].Ply != 0 {
		t.Fatal("wrong side moved first")
	}
	for _, m := range []struct {
		number, peer string
		from, to     byte
	}{{a, b, 0x43, 0x44}, {b, a, 0x46, 0x45}} {
		move := exchange(m.number, 0x19, []byte{0x11, 0, m.from, m.to}, 0x59)
		inbox := s.Players[m.peer].Pending
		if len(inbox) == 0 || !bytes.Equal(inbox[len(inbox)-1][56:], move) || bytes.Contains(move[8:40], []byte{m.from}) {
			t.Fatal("boards disagree after move")
		}
	}
	result := exchange(a, 0x19, []byte{0x30, 0, 0, 0}, 0x56)
	if result[1] != 1 || !s.Rooms[id].Finished {
		t.Fatal("resignation did not award the other seat")
	}
	exchange(a, 0x13, nil, 0x53)
	if s.Rooms[id] != nil || len(s.Players[b].Pending) != 2 || s.Players[b].Pending[0][52] != 0x56 || s.Players[b].Pending[1][52] != 0x53 {
		t.Fatal("stale room after leave")
	}
	rank := exchange(a, 0x20, []byte{0x22, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0x60)
	if rank[1] != 2 || !bytes.HasPrefix(rank[12:], []byte(b)) || binary.LittleEndian.Uint32(rank[36:]) != 1 || binary.LittleEndian.Uint32(rank[40:]) != 1 || rank[51] != janggiStartingGrade {
		t.Fatalf("winner missing from first place %x", rank)
	}
}

func TestJanggiLoginClearsAbandonedRoom(t *testing.T) {
	s := &janggiState{Players: map[string]*janggiPlayer{}, Rooms: map[uint32]*janggiRoom{}}
	n := "01012340001"
	s.command(n, 0, make([]byte, 24))
	s.command(n, 0x10, make([]byte, 8))
	id := s.Players[n].Room
	s.Rooms[id].Updated = time.Now().Add(-25 * time.Hour).Unix()
	s.command("01012340002", 0, make([]byte, 24))
	if len(s.Rooms) != 0 || s.Players[n].Room != 0 || !s.valid() {
		t.Fatal("abandoned room survives login")
	}
	s.command(n, 0x10, make([]byte, 8))
	s.command(n, 0, make([]byte, 24))
	if len(s.Rooms) != 0 || s.Players[n].Room != 0 || !s.valid() {
		t.Fatal("returning handset is still seated")
	}
}
