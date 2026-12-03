// Package networkd emulates the LGT carrier DRM / server-authentication handshake
// that LGT WIPI-C (raptor) games poll for before they will start.
//
// aram-core routes the raptor network ordinals (106/238 and any related
// connect/send/recv) to a NetBackend. The default is a no-op that preserves
// today's behavior; aram-emu injects a real backend from this package.
package networkd

import (
	"errors"
	"strings"

	"github.com/mirusu400/aram-networkd/protocol"
)

type Memory = protocol.Memory
type Call = protocol.Call
type Completion = protocol.Completion
type CompletionSource = protocol.CompletionSource
type NetBackend = protocol.NetBackend

// Nop is the default backend: it declines every ordinal, preserving the
// runtime's existing (unimplemented) behavior.
type Nop struct{}

func (Nop) Handle(Call, Memory) (uint32, bool) { return 0, false }

const (
	// The LGT carrier DRM/auth handshake a raptor Clet drives through these
	// ordinals; the runtime routes them here.
	lgtAuthConnectOrdinal = protocol.RaptorConnectOrdinal
	lgtAuthStatusOrdinal  = protocol.RaptorStatusOrdinal

	// lgtCarrierResponseEvent is the CletHandleEvent type LGT delivers the
	// server response on. 하이브리드 releases its "서버 접속중" wait when it
	// arrives; the handler reads a small response struct from the event's data
	// pointer and its status from arg1, so a zeroed success response suffices.
	lgtCarrierResponseEvent = uint32(1800)

	// lgtCompletionDelayFrames lets the title finish registering its session
	// and paint its wait screen before the response is posted.
	lgtCompletionDelayFrames = 3

	// lgtAuthResultCode is the DRM auth-result opcode the title both requests
	// (carried in the ordinal's opcode register) and validates as its success
	// status. A raptor title interleaves plain carrier connect/keepalive
	// messages (acked with status 0) with this DRM auth request; its
	// auth-result handler compares the response status against this code, so
	// the completion must echo it back rather than a bare zero, or the title
	// treats the DRM step as failed and re-prompts.
	lgtAuthResultCode = uint32(0x5001)

	// DefaultSubscriberNumber is the offline test handset's virtual number.
	DefaultSubscriberNumber = "01012341234"
)

// Grant is a NetBackend that emulates a successful LGT carrier DRM/auth
// handshake: it accepts the auth ordinals and delivers a synthetic success
// response, so titles that gate startup on the carrier server run without a
// live carrier (the "인증 우회" cheat). It handles only the auth ordinals so
// unrelated network traffic still falls through to the runtime default.
type Grant struct{ number string }

// NewGrant configures the simulated handset's subscriber number.
func NewGrant(number string) (Grant, error) {
	if len(number) == 0 || len(number) > 12 || strings.Trim(number, "0123456789") != "" {
		return Grant{}, errors.New("virtual handset number must contain 1 to 12 digits")
	}
	return Grant{number: number}, nil
}

func (g Grant) SubscriberNumber() string {
	if g.number == "" {
		return DefaultSubscriberNumber
	}
	return g.number
}

func isSubscriberIdentityCall(call Call) bool {
	return call.Ordinal == lgtAuthConnectOrdinal &&
		call.Args[0] != 0 && call.Args[1] == 0 && call.Args[2] != 0
}

func (g Grant) Handle(call Call, mem Memory) (uint32, bool) {
	if isSubscriberIdentityCall(call) {
		value := g.SubscriberNumber() + "\x00"
		if call.Args[2] < uint32(len(value)) {
			return ^uint32(0), true
		}
		if err := mem.WriteBytes(
			call.Args[0], []byte(value),
		); err != nil {
			return ^uint32(0), true
		}
		return 0, true
	}
	if call.IsCarrierRequest() {
		return 0, true
	}
	return 0, false
}

func (Grant) Complete(call Call) *Completion {
	if isSubscriberIdentityCall(call) {
		// Identity-buffer reads are synchronous. Posting the carrier response
		// event here would make the title interpret an unrelated phone-number
		// lookup as a completed DRM handshake.
		return nil
	}
	switch call.Ordinal {
	case lgtAuthConnectOrdinal, lgtAuthStatusOrdinal:
		// The request opcode identifies the handshake message. The connect
		// ordinal carries it in r0; the status dispatcher carries it in r1.
		opcode := call.Args[0]
		if call.Ordinal == lgtAuthStatusOrdinal {
			opcode = call.Args[1]
		}
		// Ack a carrier connect/keepalive with status 0; answer the DRM auth
		// request with the auth-result code as its success status.
		arg1 := uint32(0)
		if opcode == lgtAuthResultCode {
			arg1 = lgtAuthResultCode
		}
		return &Completion{
			Event:       lgtCarrierResponseEvent,
			Arg1:        arg1,
			Response:    make([]byte, 16),
			DelayFrames: lgtCompletionDelayFrames,
		}
	}
	return nil
}
