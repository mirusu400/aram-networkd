package protocol

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
)

const (
	NurseGifts   = "nurse-gifts"
	NurseBilling = "nurse-billing"
)

type NurseGift struct {
	To     string
	Amount int
}

// ParseNurse consumes a complete query, gift or carrier checkout. Each uses a
// new connection. A zero count means that more guest bytes are needed.
func ParseNurse(service string, data []byte) (NurseGift, int, error) {
	var op NurseGift
	if len(data) > 256 {
		return op, 0, ErrInvalidFrame
	}
	if service == NurseBilling {
		const prefix = "CASH|0|nurse2|04490075|00027B4C00"
		if len(data) < len(prefix) {
			if bytes.HasPrefix([]byte(prefix), data) {
				return op, 0, nil
			}
			return op, 0, ErrInvalidFrame
		}
		if !bytes.HasPrefix(data, []byte(prefix)) {
			return op, 0, ErrInvalidFrame
		}
		fields := strings.Split(string(data[len(prefix):]), "|")
		if len(fields) < 4 || (len(fields) == 4 && fields[3] == "") {
			return op, 0, nil
		}
		prices := [6]string{"500", "1000", "1500", "2000", "2500", "2900"}
		if len(fields) != 4 || len(fields[0]) != 1 || fields[0][0] < '1' || fields[0][0] > '6' || prices[fields[0][0]-'1'] != fields[1] || fields[3] != "0" {
			return op, 0, ErrInvalidFrame
		}
		if _, err := strconv.ParseInt(fields[2], 10, 64); err != nil {
			return op, 0, ErrInvalidFrame
		}
		return op, len(data), nil
	}
	if service != NurseGifts {
		return op, 0, ErrInvalidFrame
	}
	if len(data) < 4 {
		return op, 0, nil
	}
	n := binary.BigEndian.Uint32(data)
	if n == 0 || n > 252 {
		return op, 0, ErrInvalidFrame
	}
	if uint32(len(data)-4) < n {
		return op, 0, nil
	}
	fields := strings.Split(string(data[4:4+n]), "\t")
	if len(fields) < 3 || !validHandsetNumber(fields[1]) || fields[2] != "nurse2" {
		return op, 0, ErrInvalidFrame
	}
	switch fields[0] {
	case "GG":
		if len(fields) != 3 {
			return op, 0, ErrInvalidFrame
		}
	case "SG":
		if len(fields) != 5 || !validHandsetNumber(fields[3]) {
			return op, 0, ErrInvalidFrame
		}
		amount, err := strconv.Atoi(fields[4])
		if err != nil || amount < 1 || amount > 999999999 || strconv.Itoa(amount) != fields[4] {
			return op, 0, ErrInvalidFrame
		}
		op = NurseGift{To: fields[3], Amount: amount}
	default:
		return op, 0, ErrInvalidFrame
	}
	return op, 4 + int(n), nil
}

func nurseFrame(body string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
}

func NurseChargeReply() []byte {
	const ack = "SASH|0|"
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(ack))), ack...)
}

// The original sender reads the full receipt and accepts a payload of at least
// eight bytes before debiting its local balance.
func NurseGiftSent(amount int) []byte { return nurseFrame("SG\tOK\t" + strconv.Itoa(amount) + "\tE") }

func NurseGiftReply(sender string, amount int) []byte {
	if sender == "" {
		return nurseFrame("GG\tOK\tE")
	}
	return nurseFrame("GG\tOK\t" + strconv.Itoa(amount) + "\t" + sender + "\tE")
}
