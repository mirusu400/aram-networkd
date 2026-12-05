package protocol

import (
	"encoding/binary"
	"strings"
)

// Jinjja Janggi's packet pool allocates 512 bytes, including 20 bytes of
// private object metadata. The server's carrier envelope occupies 48 bytes.
const (
	JanggiPacketLimit = 512 - 20
	janggiEnvelope    = 48
)

// JanggiRequest is one complete KTF datagram. Payload starts after the
// carrier header and, for a game command, after its four-byte command header.
type JanggiRequest struct {
	Category byte
	Command  byte
	Payload  []byte
}

func isJanggiHost(name string) bool {
	return strings.EqualFold(strings.TrimSuffix(name, "."), "mojess.com")
}

// BREWVirtualHost resolves the supported carrier services into the local
// emulated handset address space. It never consults the host resolver.
func BREWVirtualHost(name string) ([4]byte, bool) {
	if isJanggiHost(name) {
		return [4]byte{192, 0, 2, 1}, true
	}
	return [4]byte{}, false
}

func ParseJanggi(packet []byte) (JanggiRequest, error) {
	if len(packet) < 4 || len(packet) > JanggiPacketLimit || packet[0] != 'M' {
		return JanggiRequest{}, ErrInvalidFrame
	}
	header := int(packet[3])
	// The first request identifies the handset and screen. Subsequent
	// datagrams on the same connection use a four-byte header.
	full := packet[1] == '1' && header == 56
	short := packet[1] == 'N' && header == 4
	if (!full && !short) || len(packet) < header {
		return JanggiRequest{}, ErrInvalidFrame
	}
	req := JanggiRequest{Category: packet[2], Payload: packet[header:]}
	switch req.Category {
	case 1: // Information usage fees, rate-plan query 16, game service 2
		if len(req.Payload) != 56 ||
			binary.LittleEndian.Uint32(req.Payload[4:8]) != 16 ||
			binary.LittleEndian.Uint32(req.Payload[8:12]) != 2 {
			return JanggiRequest{}, ErrInvalidFrame
		}
	case 2: // Notice query
		if len(req.Payload) != 24 {
			return JanggiRequest{}, ErrInvalidFrame
		}
	case 5: // Game service command
		if len(req.Payload) < 4 {
			return JanggiRequest{}, ErrInvalidFrame
		}
		req.Command = req.Payload[0]
		req.Payload = req.Payload[4:]
	default:
		return JanggiRequest{}, ErrInvalidFrame
	}
	return req, nil
}

// janggiReply builds the receive stream consumed by ISocket::Read. The
// carrier prefix declares the following MN message length in network order.
// Words inside the game-specific payload are usually little endian.
func janggiReply(category byte, payloadSize int) []byte {
	const prefix = janggiEnvelope + 4
	if payloadSize < 0 || payloadSize > JanggiPacketLimit-prefix {
		return nil
	}
	packet := make([]byte, prefix+payloadSize)
	binary.BigEndian.PutUint32(packet[40:44], uint32(4+payloadSize))
	copy(packet[janggiEnvelope:], []byte{'M', 'N', category, 4})
	return packet
}

// JanggiNoticeReply supplies the virtual server's own Korean bulletin.
func JanggiNoticeReply() []byte {
	// "아람 장기 대기실에 오신 것을 환영합니다." in the handset's CP949 encoding.
	const notice = "\xbe\xc6\xb6\xf7 \xc0\xe5\xb1\xe2 \xb4\xeb\xb1\xe2\xbd\xc7\xbf\xa1 \xbf\xc0\xbd\xc5 \xb0\xcd\xc0\xbb \xc8\xaf\xbf\xb5\xc7\xd5\xb4\xcf\xb4\xd9."
	packet := janggiReply(2, 12+len(notice))
	body := packet[janggiEnvelope+4:]
	binary.LittleEndian.PutUint32(body[8:12], uint32(len(notice)))
	copy(body[12:], notice)
	return packet
}

// JanggiFeeReply fills the three numbers in the game's built-in fee guide:
// zero won per packet, a 100-move example, and zero won for the example.
func JanggiFeeReply() []byte {
	packet := janggiReply(1, 24+3*4)
	body := packet[janggiEnvelope+4:]
	binary.LittleEndian.PutUint32(body[20:24], 3)
	binary.LittleEndian.PutUint32(body[28:32], 100)
	return packet
}

// JanggiCommandReply encodes a command in the game's response namespace.
// A payload exceeding the handset's receive buffer returns nil.
func JanggiCommandReply(command, status byte, payload []byte) []byte {
	packet := janggiReply(5, 4+len(payload))
	if packet != nil {
		body := packet[janggiEnvelope+4:]
		body[0], body[1] = command, status
		copy(body[4:], payload)
	}
	return packet
}
