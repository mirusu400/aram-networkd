package protocol

import (
	"encoding/binary"
	"fmt"
	"math"
)

// The carrier prepends a 48-byte receive envelope. The application byte count
// at offset 40 is network-order even for little-endian Kart packets.
func brewDatagramReply(payload []byte) []byte {
	data := make([]byte, 48, len(payload)+48)
	binary.BigEndian.PutUint32(data[40:], uint32(len(payload)))
	return append(data, payload...)
}

func personalRank(rows []RankingEntry, number string) (uint32, uint32) {
	for i, e := range rows {
		if e.Player == number {
			return uint32(i + 1), uint32(e.Score)
		}
	}
	return 0, 0
}

// ResolveBREWRanking processes one KTF application datagram. The subscriber
// identity comes from the handset session, as it did on the carrier network.
func ResolveBREWRanking(entries []RankingEntry, service, number string, frame []byte) ([]RankingEntry, []byte, error) {
	if !validPhone(number) {
		return entries, nil, ErrInvalidFrame
	}
	switch service {
	case KartRanking:
		return kartRanking(entries, number, frame)
	case ThiefRanking:
		// The game builds a fixed report from its score and character data.
		if len(frame) != 16 || frame[0] != 'a' || frame[1] != 0 || binary.BigEndian.Uint16(frame[2:]) != 10 || binary.LittleEndian.Uint32(frame[4:]) != 20001 || frame[14] != brewChecksum(frame[4:14]) {
			return entries, nil, ErrInvalidFrame
		}
		score := binary.LittleEndian.Uint32(frame[8:])
		if score > math.MaxInt32 {
			return entries, nil, ErrInvalidFrame
		}
		next, ok := recordBest(entries, RankingEntry{Board: service, Player: number, Score: int64(score)})
		if !ok {
			return entries, nil, ErrQuota
		}
		rank, _ := personalRank(boardRows(next, service), number)
		payload := make([]byte, 8)
		binary.BigEndian.PutUint32(payload[4:], rank)
		return next, brewDatagramReply(payload), nil
	case KafraRanking:
		return kafraRanking(entries, number, frame)
	default:
		return entries, nil, ErrInvalidFrame
	}
}

func brewChecksum(b []byte) byte {
	var sum byte
	for _, v := range b {
		sum += v
	}
	return sum
}

// The fixed-width PCS field on KTF handsets has room for eleven digits.
func brewSubscriberLabel(number string) string {
	return number[max(0, len(number)-11):]
}

func kartRanking(entries []RankingEntry, number string, frame []byte) ([]RankingEntry, []byte, error) {
	le := binary.LittleEndian
	if len(frame) < 20 || uint64(le.Uint32(frame[4:])) != uint64(len(frame)-20) || le.Uint16(frame[12:]) != 100 {
		return entries, nil, ErrInvalidFrame
	}
	cmd := le.Uint32(frame)
	var payload []byte
	switch cmd {
	case 1: // Sign in and resolve the rider name before requesting RP.
		if len(frame) != 34 {
			return entries, nil, ErrInvalidFrame
		}
		payload = make([]byte, 14)
		// Two bytes of metadata precede the zero-terminated rider name.
		copy(payload[2:13], brewSubscriberLabel(number))
	case 4:
		if len(frame) != 20 {
			return entries, nil, ErrInvalidFrame
		}
		// The ranking menu copies three bytes of the rider's cumulative RP
		// into the header before sending the zero-length update.
		rp := uint32(frame[15]) | uint32(frame[16])<<8 | uint32(frame[17])<<16
		next, ok := recordBest(entries, RankingEntry{Board: KartRanking, Player: number, Score: int64(rp)})
		if !ok {
			return entries, nil, ErrQuota
		}
		entries = next
		rank, score := personalRank(boardRows(entries, KartRanking), number)
		payload = make([]byte, 28)
		le.PutUint32(payload, score)
		le.PutUint32(payload[4:], rank)
	default:
		return entries, nil, ErrInvalidFrame
	}
	header := make([]byte, 20, len(payload)+20)
	le.PutUint32(header, 1000+cmd)
	le.PutUint32(header[4:], uint32(len(payload)))
	return entries, brewDatagramReply(append(header, payload...)), nil
}

func kafraRanking(entries []RankingEntry, number string, frame []byte) ([]RankingEntry, []byte, error) {
	be := binary.BigEndian
	if len(frame) < 4 || frame[1] != 0 {
		return entries, nil, ErrInvalidFrame
	}
	size := int(be.Uint16(frame[2:]))
	if (size == 0 && len(frame) != 4) || (size != 0 && (len(frame) != size+5 || frame[len(frame)-1] != brewChecksum(frame[4:4+size]))) {
		return entries, nil, ErrInvalidFrame
	}
	op := frame[0]
	var payload []byte
	switch op {
	case 255: // The handset sends its association marker and then its request.
		if size != 0 {
			return entries, nil, ErrInvalidFrame
		}
		return entries, nil, nil
	case 0, 1:
		if op == 1 {
			if size != 8 {
				return entries, nil, ErrInvalidFrame
			}
			// The game orders characters by cumulative experience, then by
			// zeny. The shared scoreboard's second field is the tiebreaker.
			experience, zeny := be.Uint32(frame[4:]), be.Uint32(frame[8:])
			if experience > math.MaxInt32 || zeny > math.MaxInt32 {
				return entries, nil, ErrInvalidFrame
			}
			next, ok := recordBest(entries, RankingEntry{Board: KafraRanking, Player: number, Score: int64(experience), Experience: int64(zeny)})
			if !ok {
				return entries, nil, ErrQuota
			}
			entries = next
		} else if size != 0 {
			return entries, nil, ErrInvalidFrame
		}
		op = 0 // The same personal-rank reply also advances the submission flow.
		rank, _ := personalRank(boardRows(entries, KafraRanking), number)
		if rank != 0 {
			payload = be.AppendUint32(nil, rank)
		}
	case 2:
		if size != 4 {
			return entries, nil, ErrInvalidFrame
		}
		rows := boardRows(entries, KafraRanking)
		start := be.Uint32(frame[4:])
		if start == 0 {
			start = 1
		}
		for i := uint64(start) - 1; i < uint64(len(rows)) && len(payload) < 5*23; i++ {
			row := rows[i]
			payload = be.AppendUint32(payload, uint32(i+1))
			payload = be.AppendUint32(payload, uint32(row.Score))
			payload = be.AppendUint32(payload, uint32(row.Experience))
			// The game shows the four rightmost bytes, including for short numbers.
			payload = fmt.Appendf(payload, "%11s", brewSubscriberLabel(row.Player))
		}
	case 3: // Information usage fee per packet on the virtual carrier.
		if size != 0 {
			return entries, nil, ErrInvalidFrame
		}
		payload = be.AppendUint32(nil, 0)
	default:
		return entries, nil, ErrInvalidFrame
	}
	header := []byte{op, 0, 0, 0}
	be.PutUint16(header[2:], uint16(len(payload)))
	return entries, brewDatagramReply(append(header, payload...)), nil
}
