package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// KTF Demon Hunter carries the CASH, CKN_C and CKN_U prefixes, product/price
// fields and response tags in its shopping client. The model handles the wire
// operation once per connection, independently of a carrier account.
func TestModeledSocketResponsesAndEndpointIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, host        string
		port              uint16
		request, response []byte
	}{
		{"gpang-auth", "222.237.78.175", 40240, []byte{0, 0, 0, 3, 'I', 'R', 9}, []byte{0, 0, 0, 12, 'I', 'R', 'O', 'K', 0, 0, 0, 0, 0, 0, 0, 0}},
		{"gpang-cash", "222.237.78.175", 10020, []byte("CASH|0|demon|05590091|00635C002|100|"), []byte{0, 4, 'S', 'A', 'S', 'H'}},
		{"gpang-balance", "222.237.78.175", 10020, []byte("CKN_C|0|demon|0|00635C002"), append([]byte{0, 13}, []byte("SKN_C|0|9999|")...)},
		{"gpang-unknown", "222.237.78.175", 10020, []byte("UNKNOWN|0|example|"), nil},
		{"gpang-pay", "222.237.78.175", 10020, []byte("CKN_U|0|demon|05590091|00635C002|1.00"), append([]byte{0, 8}, []byte("SKN_U|0|")...)},
		{"dragoneyes", "211.110.18.253", 8501, []byte{2, 0, 0xf8, 0x2a}, []byte{3, 0, 0xf9, 0x2a, 0}},
		{"snowboard-data", "211.234.104.44", 10279, []byte("0311"), []byte("0311000000000001000000001000000000000000")},
		{"snowboard-extended", "211.234.104.44", 10279, []byte("0111"), append([]byte("0011000000610001000000001000000000000000"), []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0x20, 0, 0, 0, 0, 0, 0, 0, 0}...)},
		{"snowboard-gateway", "203.236.40.219", 6200, make([]byte, 83), append(append(make([]byte, 4), append([]byte{'0'}, make([]byte, 37)...)...), '0')},
		{"foreign-host", "127.0.0.1", 8501, []byte{2, 0, 0xf8, 0x2a}, nil},
		{"foreign-port", "211.110.18.253", 8502, []byte{2, 0, 0xf8, 0x2a}, nil},
		{"unknown-dragon-opcode", "211.110.18.253", 8503, []byte{2, 0, 1, 0}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, err := ExchangeSocket(tc.host, tc.port, 0, "", tc.request[:1], nil, 4096, 4096)
			if err != nil || first.Consumed != 0 || len(first.Response) != 0 {
				t.Fatalf("partial request: %+v / %v", first, err)
			}
			full, err := ExchangeSocket(tc.host, tc.port, 0, "", tc.request, nil, 4096, 4096)
			wantConsumed := len(tc.request)
			if SocketEndpoint(tc.host, tc.port) == "" {
				wantConsumed = 0
			}
			if err != nil || full.Consumed != wantConsumed || !bytes.Equal(full.Response, tc.response) {
				t.Fatalf("request consumed %d, reply %x, error %v", full.Consumed, full.Response, err)
			}
			if tc.port == 10020 {
				next, err := ExchangeSocket(tc.host, tc.port, uint64(full.Consumed), "", tc.request, nil, 4096, 4096)
				if err != nil || next.Consumed != len(tc.request) || len(next.Response) != 0 {
					t.Fatalf("later billing write = %+v / %v", next, err)
				}
			}
		})
	}
}

func funterPacket(code uint16, body []byte) []byte {
	p := make([]byte, 8+len(body))
	binary.LittleEndian.PutUint32(p, uint32(len(p)))
	binary.LittleEndian.PutUint16(p[4:], 0xffff)
	binary.LittleEndian.PutUint16(p[6:], code)
	copy(p[8:], body)
	return p
}

func TestSocketExchangeFileContinuationAndQuota(t *testing.T) {
	files := map[string][]byte{"stage.dat": bytes.Repeat([]byte{0xee}, 8193), "../outside": {1}, "": {2}}
	serve := func(selected string, frame []byte, limit uint64) (SocketResult, error) {
		return ExchangeSocket("211.115.203.17", 15102, 0, selected, frame, files, 16384, limit)
	}
	reply, err := serve("", funterPacket(1600, nil), 48)
	if err != nil || len(reply.Response) != 48 || binary.LittleEndian.Uint32(reply.Response[16:]) != 1 || string(bytes.TrimRight(reply.Response[32:48], "\x00")) != "stage.dat" {
		t.Fatalf("catalogue = %x, %v", reply.Response, err)
	}
	if _, err := serve("", funterPacket(1600, nil), 47); !errors.Is(err, ErrQuota) {
		t.Fatalf("catalogue quota = %v", err)
	}
	body := make([]byte, 32)
	copy(body[16:], "stage.dat")
	frame := funterPacket(1602, body)
	if _, err := serve("", frame, 20); !errors.Is(err, ErrQuota) {
		t.Fatal("first chunk exceeded response quota")
	}
	reply, err = serve("", frame, 8208)
	if err != nil || reply.File != "stage.dat" || !bytes.Equal(reply.Response[16:], files["stage.dat"][:8192]) {
		t.Fatalf("first chunk length %d, selection %q, err %v", len(reply.Response), reply.File, err)
	}
	next := funterPacket(1604, binary.LittleEndian.AppendUint32(nil, 8192))
	reply, err = serve(reply.File, next, 17)
	if err != nil || !bytes.Equal(reply.Response, funterPacket(1605, []byte{0, 0, 0, 0, 1, 0, 0, 0, 0xee})) {
		t.Fatalf("continuation = %x %v", reply.Response, err)
	}
	if _, err = serve("../outside", next, 17); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("invalid file selection = %v", err)
	}
}

func TestSocketExchangeAtomicFrames(t *testing.T) {
	auth := []byte{0, 0, 0, 3, 'I', 'R', 9}
	exchange := func(request []byte, maxFrame, maxReply uint64) (SocketResult, error) {
		return ExchangeSocket("222.237.78.175", 40240, 0, "", request, nil, maxFrame, maxReply)
	}
	request := append(bytes.Clone(auth), auth[:3]...)
	reply, err := exchange(request, 32, 16)
	if err != nil || reply.Consumed != len(auth) || len(reply.Response) != 16 {
		t.Fatalf("complete frame plus partial tail = %+v / %v", reply, err)
	}
	for _, tc := range []struct {
		data         []byte
		frame, reply uint64
		err          error
	}{
		{auth, 6, 16, ErrQuota},
		{append(bytes.Clone(auth), auth...), 32, 31, ErrQuota},
		{append(bytes.Clone(auth), 0xff, 0xff, 0xff, 0xff), 32, 32, ErrInvalidFrame},
	} {
		reply, err := exchange(tc.data, tc.frame, tc.reply)
		if !errors.Is(err, tc.err) || reply.Consumed != 0 || len(reply.Response) != 0 {
			t.Fatalf("failed exchange = %+v / %v", reply, err)
		}
	}
}
