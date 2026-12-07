package protocol

import "strings"

const (
	KartRanking  = "kart-rp"
	KafraRanking = "kafra-quest"
	ThiefRanking = "ragnarok-thief"
)

// Handset-local DNS addresses are stable across socket lifetimes. Several KTF
// games finish DNS before they allocate the socket that sends the datagram.
var brewHosts = [...]struct {
	name    string
	port    uint16
	ranking string
}{
	{"mojess.com", 2000, ""},
	{"brew12.entaz.com", 15701, KartRanking},
	{"rank016.granking.com", 7071, KafraRanking},
	{"ragmoranking.granking.com", 9798, ThiefRanking},
}

// BREWVirtualHost resolves modeled services without consulting host DNS.
func BREWVirtualHost(name string) ([4]byte, bool) {
	name = strings.TrimSuffix(name, ".")
	for i, host := range brewHosts {
		if strings.EqualFold(name, host.name) {
			return [4]byte{192, 0, 2, byte(i + 1)}, true
		}
	}
	return [4]byte{}, false
}

// BREWVirtualName identifies the game service selected by a resolved address.
func BREWVirtualName(address [4]byte) (string, bool) {
	i := int(address[3]) - 1
	if address[0] != 192 || address[1] != 0 || address[2] != 2 || i < 0 || i >= len(brewHosts) {
		return "", false
	}
	return brewHosts[i].name, true
}

// BREWRankingService identifies game services implemented by the ranking store.
func BREWRankingService(host string, port uint16) string {
	for _, service := range brewHosts {
		if service.port == port && strings.EqualFold(strings.TrimSuffix(host, "."), service.name) {
			return service.ranking
		}
	}
	return ""
}

// Janggi delivers asynchronous messages even when the handset has not sent a
// request. Other modeled BREW services reply to each datagram synchronously.
func BREWCanPoll(host string, port uint16) bool { return isJanggiHost(host) && port == 2000 }
