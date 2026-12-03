package protocol

import (
	"bytes"
	"encoding/binary"
)

// MaxCarrierPacket is the WIPI socket's per-write limit.
const MaxCarrierPacket = 1 << 20

// CarrierExchange returns the virtual carrier's reply to one recognized
// handset request. An empty reply leaves the guest's read pending.
type CarrierExchange func(request []byte) []byte

type carrierRequest uint8

const (
	carrierUnknown carrierRequest = iota
	carrierUserInfo
	carrierDeviceInfo
	carrierTestPhone
	carrierEcho
)

func classifyCarrierRequest(request []byte) carrierRequest {
	if len(request) > MaxCarrierPacket {
		return carrierUnknown
	}
	if len(request) >= 8 && request[4] == 0xff && request[5] == 0xff {
		switch binary.LittleEndian.Uint16(request[6:]) {
		case 0x2711:
			return carrierUserInfo
		case 0x28a0:
			return carrierDeviceInfo
		}
		return carrierUnknown
	}
	switch {
	case bytes.HasPrefix(request, []byte("MIDAS_TESTPHONE_AUTH ")):
		return carrierTestPhone
	case bytes.HasPrefix(request, []byte("ENSLGT")):
		return carrierEcho
	case len(request) == 28 && binary.LittleEndian.Uint32(request) == 0x00010014:
		return carrierEcho
	}
	return carrierUnknown
}

// IsLGTCarrierRequest reports whether a WIPI socket write belongs to a
// modeled handset exchange. Unrecognized writes remain on their original socket.
func IsLGTCarrierRequest(request []byte) bool {
	return classifyCarrierRequest(request) != carrierUnknown
}

// LGTCarrierReply implements the retired carrier's modeled handset handshakes.
// The fixed-width fields include the empty message length used by guest readers.
func LGTCarrierReply(request []byte) []byte {
	switch classifyCarrierRequest(request) {
	case carrierTestPhone:
		return []byte{0x0f}
	case carrierEcho:
		return bytes.Clone(request)
	case carrierUserInfo, carrierDeviceInfo:
		code := binary.LittleEndian.Uint16(request[6:]) + 1
		size := 8 + 1 + 2 // header, status, empty message length
		if code == 0x28a1 {
			size += 11 // fixed-width handset field
		}
		reply := make([]byte, size)
		binary.LittleEndian.PutUint32(reply, uint32(size))
		reply[4], reply[5] = 0xff, 0xff
		binary.LittleEndian.PutUint16(reply[6:], code)
		return reply
	}
	return nil
}
