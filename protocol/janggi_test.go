package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestJanggiCarrierPackets(t *testing.T) {
	if SocketEndpoint("mojess.com", 2000) != "janggi" || SocketEndpoint("MOJESS.COM.", 2000) != "janggi" || SocketEndpoint("mojess.com", 2001) != "" {
		t.Fatal("unexpected Janggi endpoint mapping")
	}
	if addr, ok := BREWVirtualHost("Mojess.com."); !ok || addr != [4]byte{192, 0, 2, 1} {
		t.Fatalf("virtual BREW address %v, %t", addr, ok)
	}
	if _, ok := BREWVirtualHost("online.mojess.com"); ok {
		t.Fatal("resolved an unknown hostname")
	}
	full := make([]byte, 56+24)
	copy(full, []byte{'M', '1', 2, 56})
	binary.LittleEndian.PutUint32(full[64:], 16)
	req, err := ParseJanggi(full)
	if err != nil || req.Category != 2 || !bytes.Equal(req.Payload, full[56:]) {
		t.Fatalf("notice request = %+v, %v", req, err)
	}
	short := []byte{'M', 'N', 5, 4, 0x20, 0, 0, 0, 0x22, 0}
	req, err = ParseJanggi(short)
	if err != nil || req.Command != 0x20 || !bytes.Equal(req.Payload, short[8:]) {
		t.Fatalf("command request = %+v, %v", req, err)
	}
	for _, packet := range [][]byte{nil, full[:20], full[:len(full)-1], short[:7], {'M', 'N', 2, 56}, {'M', 'N', 3, 4}, append(short, make([]byte, JanggiPacketLimit)...)} {
		if _, err := ParseJanggi(packet); !errors.Is(err, ErrInvalidFrame) {
			t.Fatalf("accepted invalid Janggi request of %d bytes", len(packet))
		}
	}
}

func TestJanggiRepliesFitGuestReads(t *testing.T) {
	packet := JanggiNoticeReply()
	if int(binary.BigEndian.Uint32(packet[40:44])) != len(packet)-48 || !bytes.Equal(packet[48:52], []byte{'M', 'N', 2, 4}) {
		t.Fatal("incorrect carrier notice framing")
	}
	if int(binary.LittleEndian.Uint32(packet[60:64])) != len(packet)-64 || !bytes.HasPrefix(packet[64:], []byte{0xbe, 0xc6, 0xb6, 0xf7}) {
		t.Fatal("missing Korean bulletin")
	}
	payload := bytes.Repeat([]byte{0x5a}, JanggiPacketLimit-56)
	command := JanggiCommandReply(0x40, 9, payload)
	if len(command) != JanggiPacketLimit || int(binary.BigEndian.Uint32(command[40:44])) != len(command)-48 || !bytes.Equal(command[48:56], []byte{'M', 'N', 5, 4, 0x40, 9, 0, 0}) || !bytes.Equal(command[56:], payload) {
		t.Fatal("incorrect command framing")
	}
	if JanggiCommandReply(0x40, 0, append(payload, 1)) != nil {
		t.Fatal("encoded a command larger than the guest packet")
	}
	fee := JanggiFeeReply()
	guide := fee[52:]
	if fee[50] != 1 || binary.LittleEndian.Uint32(guide[20:]) != 3 ||
		binary.LittleEndian.Uint32(guide[24:]) != 0 || binary.LittleEndian.Uint32(guide[28:]) != 100 ||
		binary.LittleEndian.Uint32(guide[32:]) != 0 {
		t.Fatal("wrong virtual packet fee, example move count, or total")
	}
}
