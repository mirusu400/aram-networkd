package server

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/mirusu400/aram-networkd/protocol"
)

const (
	maxJanggiPlayers = 1024
	maxJanggiRooms   = 512
	maxJanggiPending = 64
	janggiPageSize   = 7
)

type janggiState struct {
	NextID  uint32
	Players map[string]*janggiPlayer
	Rooms   map[uint32]*janggiRoom
}

type janggiPlayer struct {
	ID           uint32
	Name         []byte // NUL-terminated CP949 is used on the wire.
	Wins, Losses uint32
	Room         uint32
	Pending      [][]byte
}

type janggiRoom struct {
	Number                   uint32
	Seats                    [2]string
	Ready                    [2]bool
	Formation                [2]byte
	GameSeconds, TurnSeconds uint16
	Started                  bool
	Finished                 bool
	Turn                     byte
	Ply                      uint16
	Board                    [32]byte
	PreviousBoard            [32]byte
	CanUndo, UndoOffered     bool
	Timeouts                 [2]byte
	Updated                  int64
}

func (s *janggiState) valid() bool {
	if s == nil || s.Players == nil || s.Rooms == nil || len(s.Players) > maxJanggiPlayers || len(s.Rooms) > maxJanggiRooms {
		return false
	}
	ids := map[uint32]bool{}
	for number, p := range s.Players {
		if p == nil || !validSMSNumber(number) || p.ID == 0 || p.ID > s.NextID || ids[p.ID] || len(p.Name) == 0 || len(p.Name) > 19 || len(p.Pending) > maxJanggiPending {
			return false
		}
		ids[p.ID] = true
		for _, msg := range p.Pending {
			if len(msg) < 56 || len(msg) > 492 {
				return false
			}
		}
		if p.Room != 0 {
			room := s.Rooms[p.Room]
			if room == nil || !slices.Contains(room.Seats[:], number) {
				return false
			}
		}
	}
	for id, r := range s.Rooms {
		if r == nil || id == 0 || r.Number != id || r.Seats[0] == "" || r.Seats[0] == r.Seats[1] || r.Turn > 1 || (r.Started && r.Seats[1] == "") {
			return false
		}
		if r.Formation[0] > 3 || r.Formation[1] > 3 || r.Timeouts[0] > 3 || r.Timeouts[1] > 3 || (r.Finished && !r.Started) || (r.UndoOffered && !r.CanUndo) {
			return false
		}
		if r.Started && !validJanggiBoard(r.Board) || r.CanUndo && (!validJanggiBoard(r.PreviousBoard) || r.Ply == 0) {
			return false
		}
		for _, n := range r.Seats {
			if n != "" && (s.Players[n] == nil || s.Players[n].Room != id) {
				return false
			}
		}
	}
	return true
}

func validJanggiBoard(board [32]byte) bool {
	var occupied [256]bool
	for _, sq := range board {
		if sq == 0xee {
			continue
		}
		if sq>>4 > 8 || sq&15 > 9 || occupied[sq] {
			return false
		}
		occupied[sq] = true
	}
	return true
}

// The game sends request opcodes 00..30; its response dispatcher uses 40..70.
// Callers hold the database transaction across the command and peer mailboxes.
func (s *janggiState) command(number string, cmd byte, data []byte) ([]byte, error) {
	p := s.Players[number]
	if cmd == 0x00 {
		if len(data) != 24 {
			return nil, protocol.ErrInvalidFrame
		}
		s.expireRooms(time.Now())
		if p == nil {
			if len(s.Players) >= maxJanggiPlayers || s.NextID == ^uint32(0) {
				return nil, errors.New("Janggi player limit reached")
			}
			s.NextID++
			p = &janggiPlayer{ID: s.NextID, Name: []byte(number)}
			s.Players[number] = p
		} else {
			s.leave(p)
		}
		p.Pending = nil
		out := make([]byte, 92)
		copy(out, s.profile(p))
		return protocol.JanggiCommandReply(0x40, 0, out), nil
	}
	if cmd == 0x20 && len(data) == 12 && data[0] == 0x22 {
		return s.playersPage(data), nil
	}
	if p == nil {
		return nil, errors.New("Janggi handset has no active login")
	}
	switch cmd {
	case 0x01:
		s.leave(p)
		p.Pending = nil
		return protocol.JanggiCommandReply(0x41, 0, nil), nil
	case 0x05:
		if len(data) != 24 {
			return nil, protocol.ErrInvalidFrame
		}
		target := bytes.TrimRight(data[4:24], "\x00")
		for n, other := range s.Players {
			if (data[0] == 0 && binary.LittleEndian.Uint32(data[4:]) == other.ID) ||
				(data[0] != 0 && (bytes.Equal(other.Name, target) || n == string(target))) {
				return protocol.JanggiCommandReply(0x45, 0, s.profile(other)), nil
			}
		}
		return protocol.JanggiCommandReply(0x45, 14, nil), nil
	case 0x07:
		if len(data) != 32 {
			return nil, protocol.ErrInvalidFrame
		}
		name := bytes.SplitN(data[4:24], []byte{0}, 2)[0]
		if len(name) == 0 || len(name) > 19 {
			return protocol.JanggiCommandReply(0x47, 13, nil), nil
		}
		for _, other := range s.Players {
			if other != p && bytes.Equal(other.Name, name) {
				return protocol.JanggiCommandReply(0x47, 13, nil), nil
			}
		}
		p.Name = bytes.Clone(name)
		return protocol.JanggiCommandReply(0x47, 0, s.profile(p)), nil
	case 0x20:
		if len(data) != 12 {
			return nil, protocol.ErrInvalidFrame
		}
		return s.playersPage(data), nil
	case 0x21:
		if len(data) != 12 {
			return nil, protocol.ErrInvalidFrame
		}
		return s.roomList(data), nil
	case 0x30:
		return protocol.JanggiCommandReply(0x70, 0, make([]byte, 32)), nil
	}
	return s.roomCommand(number, p, cmd, data)
}

// The local service starts each account at 18급.
const janggiStartingGrade byte = 27

func (s *janggiState) profile(p *janggiPlayer) []byte {
	b := make([]byte, 60)
	binary.LittleEndian.PutUint32(b, p.ID)
	place := uint32(1)
	for _, other := range s.Players {
		if compareJanggiPlayers(other, p) < 0 {
			place++
		}
	}
	binary.LittleEndian.PutUint32(b[12:], place)
	b[19] = janggiStartingGrade
	binary.LittleEndian.PutUint32(b[28:], p.Wins)
	binary.LittleEndian.PutUint32(b[32:], p.Losses)
	copy(b[40:], p.Name)
	return b
}

func compareJanggiPlayers(a, b *janggiPlayer) int {
	if a.Wins != b.Wins {
		return cmp.Compare(b.Wins, a.Wins)
	}
	if a.Losses != b.Losses {
		return cmp.Compare(a.Losses, b.Losses)
	}
	return cmp.Compare(a.ID, b.ID)
}

func (s *janggiState) playersPage(query []byte) []byte {
	players := make([]*janggiPlayer, 0, len(s.Players))
	for _, p := range s.Players {
		players = append(players, p)
	}
	slices.SortFunc(players, compareJanggiPlayers)
	page := int(binary.LittleEndian.Uint16(query[2:]))
	start := min(page*janggiPageSize, len(players))
	end := min(start+janggiPageSize, len(players))
	b := make([]byte, 12+40*(end-start))
	b[0], b[1] = query[0], byte(end-start)
	binary.LittleEndian.PutUint16(b[2:], uint16(page))
	if end == len(players) {
		b[10] = 1
	}
	for i, p := range players[start:end] {
		row := b[12+i*40:]
		copy(row[:20], p.Name)
		binary.LittleEndian.PutUint32(row[20:], p.ID)
		binary.LittleEndian.PutUint32(row[24:], uint32(start+i+1))
		row[39] = janggiStartingGrade
		binary.LittleEndian.PutUint32(row[28:], p.Wins)
		binary.LittleEndian.PutUint32(row[32:], p.Losses)
	}
	return protocol.JanggiCommandReply(0x60, 0, b)
}

func (s *janggiState) roomList(query []byte) []byte {
	var rooms []*janggiRoom
	for _, r := range s.Rooms {
		if query[0] == 0x41 && r.Started {
			continue
		}
		rooms = append(rooms, r)
	}
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].Number < rooms[j].Number })
	page := int(binary.LittleEndian.Uint16(query[2:]))
	start := min(page*janggiPageSize, len(rooms))
	end := min(start+janggiPageSize, len(rooms))
	b := make([]byte, 16+(end-start)*24)
	b[0], b[1] = query[0], byte(end-start)
	binary.LittleEndian.PutUint16(b[2:], uint16(page))
	if end == len(rooms) {
		b[4] = 1
	}
	binary.LittleEndian.PutUint32(b[8:], uint32(len(rooms)))
	binary.LittleEndian.PutUint32(b[12:], uint32(len(s.Players)))
	for i, r := range rooms[start:end] {
		row := b[16+i*24:]
		binary.LittleEndian.PutUint32(row, r.Number)
		if r.Seats[1] != "" {
			row[6] = 1
		}
		for seat, n := range r.Seats {
			if n != "" {
				binary.LittleEndian.PutUint32(row[8+8*seat:], s.Players[n].ID)
				row[12+8*seat] = janggiStartingGrade
			}
		}
	}
	return protocol.JanggiCommandReply(0x61, 0, b)
}

func (s *janggiState) expireRooms(now time.Time) {
	for _, r := range s.Rooms {
		if now.Sub(time.Unix(r.Updated, 0)) > 24*time.Hour {
			s.leave(s.Players[r.Seats[0]])
		}
	}
}

func (s *janggiState) leave(p *janggiPlayer) {
	r := s.Rooms[p.Room]
	if r == nil {
		return
	}
	delete(s.Rooms, r.Number)
	for _, number := range r.Seats {
		other := s.Players[number]
		if other == nil {
			continue
		}
		other.Room = 0
		if other != p {
			// A slow peer must see its result even if the opponent has already
			// dismissed the rematch dialog and left the room.
			var terminal []byte
			for _, msg := range other.Pending {
				if len(msg) > 52 && msg[52] == 0x56 {
					terminal = msg
				}
			}
			other.Pending = nil
			if terminal != nil {
				other.Pending = append(other.Pending, terminal)
			}
			other.Pending = append(other.Pending, protocol.JanggiCommandReply(0x53, 0, nil))
		}
	}
}
