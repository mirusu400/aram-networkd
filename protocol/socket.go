package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

var (
	ErrInvalidFrame = errors.New("invalid local socket frame")
	ErrQuota        = errors.New("local socket byte quota exceeded")
)

func validHandsetNumber(number string) bool {
	return len(number) > 0 && len(number) <= 12 && strings.Trim(number, "0123456789") == ""
}

// SocketEndpoint identifies guest destinations with virtual service models.
func SocketEndpoint(host string, port uint16) string {
	if rank := BREWRankingService(host, port); rank != "" {
		return rank
	}
	if port == 2000 && isJanggiHost(host) {
		return "janggi"
	}
	switch host {
	case "211.239.150.135":
		if port == 8080 {
			return HeroService
		}
	case "222.237.78.175":
		switch port {
		case 40250:
			return NurseGifts
		case 10030:
			return NurseBilling
		case 40240:
			return "gpang-auth"
		case 10020:
			return "gpang-billing"
		}
	case "211.115.203.17":
		if port == 15102 {
			return "funter"
		}
	case "211.110.18.253":
		if port == 8501 || port == 8503 {
			return "dragoneyes"
		}
	case "211.234.104.44":
		if port == 10279 {
			return "snowboard-data"
		}
	case "203.236.40.219", "203.236.40.205":
		if port == 6200 {
			return "snowboard-gateway"
		}
	}
	return ""
}

type SocketResult struct {
	Consumed int
	Response []byte
	File     string // Funter filename selected for a subsequent continuation request.
}

// SocketExchange optionally resolves complete modeled requests on a shared virtual server.
type SocketExchange func(host string, port uint16, priorConsumed uint64, frame []byte, maxReply uint64) ([]byte, error)

// ExchangeSocket processes the complete frames in pending. Retain its unconsumed
// tail for the next call, add Consumed to priorConsumed, and carry File forward.
// maxFrame bounds both pending and each declared frame. maxReply bounds the total
// response. Files are read only from the supplied flat archive, with no host I/O.
// Errors discard the entire exchange. An unknown endpoint consumes zero bytes.
func ExchangeSocket(host string, port uint16, priorConsumed uint64, selectedFile string, pending []byte, files map[string][]byte, maxFrame, maxReply uint64) (SocketResult, error) {
	kind := SocketEndpoint(host, port)
	result := SocketResult{File: selectedFile}
	if kind == "" {
		return result, nil
	}
	if selectedFile != "" && (kind != "funter" || !ValidFunterName(selectedFile)) {
		return SocketResult{}, fmt.Errorf("%w: file selection", ErrInvalidFrame)
	}
	if uint64(len(pending)) > maxFrame {
		return SocketResult{}, ErrQuota
	}
	maxReply = min(maxReply, uint64(math.MaxInt))
	for result.Consumed < len(pending) {
		input := pending[result.Consumed:]
		budget := maxReply - uint64(len(result.Response))
		var reply []byte
		consumed := len(input)
		switch kind {
		case NurseGifts, NurseBilling:
			op, count, err := ParseNurse(kind, input)
			if err != nil {
				return SocketResult{}, err
			}
			if count == 0 {
				return result, nil
			}
			if count != len(input) || priorConsumed != 0 {
				return SocketResult{}, ErrInvalidFrame
			}
			consumed = count
			switch {
			case kind == NurseBilling:
				reply = NurseChargeReply()
			case op.To == "":
				reply = NurseGiftReply("", 0)
			default:
				// A standalone core has no other handset to receive a gift.
				reply = nurseFrame("SG\tE")
			}
		case "gpang-billing":
			// The game opens a fresh connection for each purchase operation.
			if priorConsumed == 0 && result.Consumed == 0 {
				if len(input) < 6 {
					return result, nil
				}
				op, partial, err := ParseKOIN(input)
				if err != nil {
					return SocketResult{}, err
				}
				if partial {
					return result, nil
				}
				if op.Product != "" {
					reply = op.Response(InitialKOIN)
				} else {
					reply = gpangBillingReply(input)
				}
			}
		case "snowboard-data":
			if len(input) < 4 {
				return result, nil
			}
			reply = snowboardDataReply(input[1])
		case "snowboard-gateway":
			if len(input) < 83 {
				return result, nil
			}
			reply = make([]byte, 43)
			reply[4], reply[42] = '0', '0'
			consumed = 83
		default:
			size, err := socketFrameSize(kind, input, maxFrame)
			if err != nil {
				return SocketResult{}, err
			}
			if size == 0 {
				return result, nil
			}
			frame := input[:size]
			consumed = size
			switch kind {
			case "gpang-auth":
				if bytes.HasPrefix(frame[4:], []byte{'I', 'R', 9}) {
					reply = make([]byte, 16)
					binary.BigEndian.PutUint32(reply, 12)
					copy(reply[4:], "IROK")
				}
			case "dragoneyes":
				if binary.LittleEndian.Uint16(frame[2:]) == 11000 {
					reply = []byte{3, 0, 0xf9, 0x2a, 0}
				}
			case "funter":
				if binary.LittleEndian.Uint16(frame[4:]) == 0xffff {
					reply, err = funterReply(&result.File, frame, files, budget)
					if err != nil {
						return SocketResult{}, err
					}
				}
			}
		}
		if uint64(len(reply)) > budget {
			return SocketResult{}, ErrQuota
		}
		result.Consumed += consumed
		result.Response = append(result.Response, reply...)
	}
	return result, nil
}

// A return size of zero means that the header or frame is still incomplete.
func socketFrameSize(kind string, pending []byte, maxFrame uint64) (int, error) {
	var size, minSize uint64
	switch kind {
	case "gpang-auth":
		if len(pending) < 4 {
			return 0, nil
		}
		size, minSize = uint64(binary.BigEndian.Uint32(pending))+4, 4
	case "dragoneyes":
		if len(pending) < 2 {
			return 0, nil
		}
		size, minSize = uint64(binary.LittleEndian.Uint16(pending))+2, 4
	case "funter":
		if len(pending) < 4 {
			return 0, nil
		}
		size, minSize = uint64(binary.LittleEndian.Uint32(pending)), 8
	default:
		return 0, ErrInvalidFrame
	}
	if size < minSize || size > maxFrame {
		return 0, fmt.Errorf("%w: declared size %d", ErrInvalidFrame, size)
	}
	if size > uint64(len(pending)) {
		return 0, nil
	}
	return int(size), nil
}

func gpangBillingReply(input []byte) []byte {
	var body string
	switch {
	case bytes.HasPrefix(input, []byte("CASH|")):
		body = "SASH"
	case bytes.HasPrefix(input, []byte("CKN_C|")):
		body = "SKN_C|0|9999|"
	case bytes.HasPrefix(input, []byte("CKN_U|")):
		body = "SKN_U|0|"
	default:
		return nil
	}
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(body))), body...)
}

func snowboardDataReply(command byte) []byte {
	reply := append([]byte{'0', command, '1', '1'}, "000000000001000000001000000000000000"...)
	if command == '1' || command == '2' {
		copy(reply, "0011")
		copy(reply[4:12], "00000061")
		extra := make([]byte, 21)
		extra[11], extra[12] = 1, 0x20
		reply = append(reply, extra...)
	}
	return reply
}

// ValidFunterName checks the flat archive's 16-byte wire-format filename.
func ValidFunterName(name string) bool {
	return name != "" && len(name) <= 16 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00")
}

func funterReply(selectedFile *string, frame []byte, files map[string][]byte, budget uint64) ([]byte, error) {
	code := binary.LittleEndian.Uint16(frame[6:])
	var body []byte
	switch code {
	case 1600:
		if budget < 20 {
			return nil, ErrQuota
		}
		var names []string
		maxRows := (min(budget, uint64(math.MaxUint32)) - 20) / 28
		for name, data := range files {
			if !ValidFunterName(name) {
				continue
			}
			if uint64(len(names)) >= maxRows || uint64(len(data)) > math.MaxUint32 {
				return nil, ErrQuota
			}
			names = append(names, name)
		}
		sort.Strings(names)
		body = make([]byte, 12+28*len(names))
		binary.LittleEndian.PutUint32(body[8:], uint32(len(names)))
		for i, name := range names {
			row := body[12+i*28:]
			binary.LittleEndian.PutUint32(row[8:], uint32(len(files[name])))
			copy(row[12:28], name)
		}
	case 1602, 1604:
		if code == 1602 {
			if len(frame) < 40 {
				body = make([]byte, 4)
				break
			}
			name := frame[24:40]
			if end := bytes.IndexByte(name, 0); end >= 0 {
				name = name[:end]
			}
			*selectedFile = string(name)
			if !ValidFunterName(*selectedFile) {
				*selectedFile = ""
			}
		} else if len(frame) < 12 || *selectedFile == "" {
			body = make([]byte, 4)
			break
		}
		file, exists := files[*selectedFile]
		status := uint32(1)
		var chunk []byte
		if exists && *selectedFile != "" {
			offset := uint64(binary.LittleEndian.Uint32(frame[8:]))
			status = 131
			if offset < uint64(len(file)) {
				status = 0
				chunk = file[offset:min(offset+8192, uint64(len(file)))]
			}
		}
		body = binary.LittleEndian.AppendUint32(nil, status)
		if status == 0 {
			if 16+uint64(len(chunk)) > budget {
				return nil, ErrQuota
			}
			body = binary.LittleEndian.AppendUint32(body, uint32(len(chunk)))
			body = append(body, chunk...)
		}
	default:
		return nil, nil
	}
	if uint64(len(body))+8 > budget {
		return nil, ErrQuota
	}
	reply := binary.LittleEndian.AppendUint32(nil, uint32(len(body)+8))
	reply = binary.LittleEndian.AppendUint16(reply, 0xffff)
	reply = binary.LittleEndian.AppendUint16(reply, code+1)
	return append(reply, body...), nil
}
