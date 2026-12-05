package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"time"

	"github.com/mirusu400/aram-networkd/protocol"
)

func (s *janggiState) roomCommand(number string, p *janggiPlayer, cmd byte, data []byte) ([]byte, error) {
	r := s.Rooms[p.Room]
	switch cmd {
	case 0x10: // Create room with the two clocks selected in 경기 설정.
		if len(data) != 8 {
			return nil, protocol.ErrInvalidFrame
		}
		if r != nil || len(s.Rooms) >= maxJanggiRooms {
			return protocol.JanggiCommandReply(0x50, 1, nil), nil
		}
		id := uint32(1)
		for s.Rooms[id] != nil {
			id++
		}
		r = &janggiRoom{Number: id, GameSeconds: binary.LittleEndian.Uint16(data[4:]), TurnSeconds: binary.LittleEndian.Uint16(data[6:])}
		r.Seats[0] = number
		p.Room = id
		s.Rooms[id] = r
	case 0x11: // Join the room selected from the returned room list.
		if len(data) != 8 {
			return nil, protocol.ErrInvalidFrame
		}
		id := binary.LittleEndian.Uint32(data)
		r = s.Rooms[id]
		if p.Room != 0 || r == nil || r.Seats[1] != "" || data[4] != 1 {
			return protocol.JanggiCommandReply(0x51, 1, nil), nil
		}
		r.Seats[1] = number
		p.Room = id
	case 0x13:
		if len(data) != 0 {
			return nil, protocol.ErrInvalidFrame
		}
		if r != nil && r.Started && !r.Finished && r.Seats[1] != "" {
			other := s.Players[r.Seats[1-slices.Index(r.Seats[:], number)]]
			other.Wins++
			p.Losses++
		}
		s.leave(p)
		return protocol.JanggiCommandReply(0x53, 0, nil), nil
	default:
		if r == nil {
			return nil, errors.New("Janggi handset is outside a room")
		}
	}
	r.Updated = time.Now().Unix()
	seat := slices.Index(r.Seats[:], number)
	if seat < 0 {
		return nil, errors.New("unknown Janggi seat")
	}
	switch cmd {
	case 0x10, 0x11:
		return s.broadcast(r, number, 0x54, s.roomStatus(r))
	case 0x18: // Both handsets must accept the post-game rematch prompt.
		if !r.Finished || len(data) != 0 {
			return nil, protocol.ErrInvalidFrame
		}
		r.Ready[seat] = true
		if !r.Ready[0] || !r.Ready[1] {
			return protocol.JanggiCommandReply(0x58, 0, nil), nil
		}
		r.Started, r.Finished = false, false
		r.Ply, r.Turn = 0, 0
		r.Ready = [2]bool{}
		r.Timeouts = [2]byte{}
		r.CanUndo, r.UndoOffered = false, false
		return s.broadcast(r, number, 0x54, s.roomStatus(r))
	case 0x12: // Position the horses and elephants, then confirm ready.
		if len(data) != 4 || data[0] > 3 {
			return nil, protocol.ErrInvalidFrame
		}
		if r.Started {
			return protocol.JanggiCommandReply(0x52, 28, nil), nil
		}
		r.Ready[seat] = data[1] != 0
		r.Formation[seat] = data[0]
		if !r.Ready[0] || !r.Ready[1] {
			return s.broadcast(r, number, 0x54, s.roomStatus(r))
		}
		r.Started = true
		r.Board = janggiOpening(r.Formation)
		b := append(s.roomStatus(r), r.position()...)
		return s.broadcast(r, number, 0x55, b)
	case 0x19:
		return s.boardCommand(r, number, seat, data)
	default:
		return nil, protocol.ErrInvalidFrame
	}
}

func (s *janggiState) enqueue(number string, msg []byte) error {
	p := s.Players[number]
	if len(p.Pending) >= maxJanggiPending {
		return errors.New("Janggi recipient mailbox is full")
	}
	p.Pending = append(p.Pending, msg)
	return nil
}

func (s *janggiState) broadcast(r *janggiRoom, sender string, cmd byte, payload []byte) ([]byte, error) {
	msg := protocol.JanggiCommandReply(cmd, 0, payload)
	for _, number := range r.Seats {
		if number != "" && number != sender {
			if err := s.enqueue(number, msg); err != nil {
				return nil, err
			}
		}
	}
	return msg, nil
}

func (s *janggiState) roomStatus(r *janggiRoom) []byte {
	b := make([]byte, 72)
	binary.LittleEndian.PutUint32(b, r.Number)
	binary.LittleEndian.PutUint16(b[12:], r.GameSeconds)
	binary.LittleEndian.PutUint16(b[14:], r.TurnSeconds)
	for i, number := range r.Seats {
		if number == "" {
			continue
		}
		row := b[16+28*i:]
		p := s.Players[number]
		binary.LittleEndian.PutUint32(row, p.ID)
		copy(row[4:24], p.Name)
		row[24] = byte(i)
		if r.Ready[i] {
			row[25] = 1
		}
	}
	if r.Seats[1] != "" {
		b[71] = 1
	}
	return b
}

// Position bytes encode file in the high nibble and rank in the low nibble.
// Pieces are indexed by colour, then general, soldiers, guards, chariots,
// cannons, elephants and horses. Each side chooses its own wing arrangement.
func janggiOpening(formation [2]byte) [32]byte {
	var board [32]byte
	for side, choice := range formation {
		arr := [16]byte{0x41, 0x03, 0x23, 0x43, 0x63, 0x83, 0x30, 0x50, 0x00, 0x80, 0x12, 0x72, 0x20, 0x70, 0x10, 0x60}
		if choice&2 != 0 {
			arr[12], arr[14] = arr[14], arr[12]
		}
		if choice&1 != 0 {
			arr[13], arr[15] = arr[15], arr[13]
		}
		for i, sq := range arr {
			if side == 1 {
				sq = 0x89 - sq
			}
			board[side*16+i] = sq
		}
	}
	return board
}

func (r *janggiRoom) position() []byte {
	b := make([]byte, 44)
	b[0], b[1] = 0x10, r.Turn
	binary.LittleEndian.PutUint16(b[4:], r.Ply)
	binary.LittleEndian.PutUint16(b[6:], r.TurnSeconds)
	copy(b[8:40], r.Board[:])
	b[40], b[41], b[42], b[43] = 3-r.Timeouts[0], 3-r.Timeouts[1], 2, 2
	return b
}

func (s *janggiState) boardCommand(r *janggiRoom, number string, seat int, data []byte) ([]byte, error) {
	if len(data) < 4 || !r.Started || r.Finished {
		return nil, protocol.ErrInvalidFrame
	}
	switch data[0] {
	case 0x30: // The player confirms "경기를 그만 두시겠습니까?"
		return s.finishGame(r, number, 1-seat, 2)
	case 0x21: // The player who just moved asks the opponent for a takeback.
		if !r.CanUndo || byte(seat) == r.Turn {
			return protocol.JanggiCommandReply(0x59, 6, nil), nil
		}
		r.UndoOffered = true
		if err := s.enqueue(r.Seats[1-seat], protocol.JanggiCommandReply(0x59, 0, []byte{0x21, 0, 0, 0})); err != nil {
			return nil, err
		}
		return nil, nil
	case 0x13:
		if !r.CanUndo || !r.UndoOffered || byte(seat) != r.Turn {
			return protocol.JanggiCommandReply(0x59, 6, nil), nil
		}
		r.Board, r.Turn, r.Ply = r.PreviousBoard, r.Turn^1, r.Ply-1
		r.CanUndo, r.UndoOffered = false, false
		return s.broadcast(r, number, 0x59, r.position())
	case 0x14: // The guest's turn timer expired.
		if byte(seat) != r.Turn {
			return protocol.JanggiCommandReply(0x59, 6, nil), nil
		}
		r.Timeouts[seat]++
		if r.Timeouts[seat] >= 3 {
			return s.finishGame(r, number, 1-seat, 1)
		}
		r.CanUndo, r.UndoOffered = false, false
	case 0x11:
		if byte(seat) != r.Turn {
			return protocol.JanggiCommandReply(0x59, 6, nil), nil
		}
		from, to := data[2], data[3]
		piece := bytes.IndexByte(r.Board[:], from)
		captured := bytes.IndexByte(r.Board[:], to)
		if from>>4 > 8 || from&15 > 9 || to>>4 > 8 || to&15 > 9 || piece < 0 || piece/16 != seat || (captured >= 0 && captured/16 == seat) {
			return protocol.JanggiCommandReply(0x59, 6, nil), nil
		}
		r.PreviousBoard, r.CanUndo, r.UndoOffered = r.Board, true, false
		if captured >= 0 {
			r.Board[captured] = 0xee
		}
		r.Board[piece] = to
		if captured >= 0 && captured%16 == 0 {
			r.CanUndo = false
			return s.finishGame(r, number, seat, 0)
		}
	default:
		return nil, protocol.ErrInvalidFrame
	}
	r.Turn ^= 1
	r.Ply++
	return s.broadcast(r, number, 0x59, r.position())
}

func (s *janggiState) finishGame(r *janggiRoom, sender string, winner int, reason byte) ([]byte, error) {
	r.Finished = true
	r.Ready = [2]bool{}
	s.Players[r.Seats[winner]].Wins++
	s.Players[r.Seats[1-winner]].Losses++
	return s.broadcast(r, sender, 0x56, []byte{reason, byte(winner), 0, 0})
}
