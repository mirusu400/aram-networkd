package protocol

import "strings"

// SMSMessage carries one virtual handset message in its original guest encoding.
type SMSMessage struct {
	ID      string
	Sender  string
	Payload []byte
}

const MaxSMSPayload = 255

// ValidSMSID accepts a canonical, caller-generated 128-bit message identifier.
func ValidSMSID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}
