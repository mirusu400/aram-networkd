// Package authd emulates the LGT carrier DRM / server-authentication handshake
// that LGT WIPI-C (raptor) games poll for before they will start.
//
// aram-core routes the raptor network ordinals (106/238 and any related
// connect/send/recv) to a NetBackend. The default is a no-op that preserves
// today's behavior; aram-emu injects a real backend from this package.
package authd

import (
	"errors"
	"strings"
)

// Memory is the guest-memory view a backend uses to read the game's requests
// and populate the session state the game reads back. All addresses are guest
// addresses; errors mirror the underlying CPU backend.
type Memory interface {
	ReadU8(addr uint32) (uint8, error)
	WriteU8(addr uint32, value uint8) error
	ReadU32(addr uint32) (uint32, error)
	WriteU32(addr uint32, value uint32) error
	ReadBytes(addr uint32, n int) ([]byte, error)
	WriteBytes(addr uint32, data []byte) error
}

// Call is one raptor network-ordinal invocation. Args holds r0..r2 as the guest
// passed them.
type Call struct {
	Ordinal uint32
	Args    [3]uint32
}

// NetBackend models the LGT carrier network/DRM service. aram-core calls Handle
// for each routed ordinal. A backend may read/write guest session memory via
// mem and returns the guest-visible result (r0). handled=false means the
// backend declines the ordinal and the runtime should apply its default.
type NetBackend interface {
	Handle(call Call, mem Memory) (result uint32, handled bool)
}

// Nop is the default backend: it declines every ordinal, preserving the
// runtime's existing (unimplemented) behavior.
type Nop struct{}

func (Nop) Handle(Call, Memory) (uint32, bool) { return 0, false }

// Completion is the asynchronous carrier response a backend asks the runtime to
// deliver to the title after a network ordinal. A real handset receives the
// DRM/server handshake result out of band; a raptor title blocks on
// "접속중"/"서버 접속중" until it arrives. The runtime posts it as a clet event
// HandleEvent(Event, Arg1, buffer) with Response written to the buffer, after
// DelayFrames so the title has settled into its wait state.
type Completion struct {
	Event       uint32
	Arg1        uint32
	Response    []byte
	DelayFrames int
}

// CompletionSource is an optional NetBackend capability: after the runtime
// routes a handled network ordinal, it asks for an asynchronous completion to
// deliver, or nil for none.
type CompletionSource interface {
	Complete(call Call) *Completion
}

const (
	// The LGT carrier DRM/auth handshake a raptor Clet drives through these
	// ordinals; the runtime routes them here.
	lgtAuthConnectOrdinal = uint32(106)
	lgtAuthStatusOrdinal  = uint32(238)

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

// IsCarrierRequest reports whether the LGT backend handles this call.
func (call Call) IsCarrierRequest() bool {
	return call.Ordinal == lgtAuthConnectOrdinal || call.Ordinal == lgtAuthStatusOrdinal
}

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
