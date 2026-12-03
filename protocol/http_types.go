package protocol

// HTTPProperty is a guest-visible HTTP header.
type HTTPProperty struct {
	Name  string
	Value string
}

type HTTPRouteProvider interface {
	Matches(rawURL string) bool
	Exchange(method, rawURL string, headers []HTTPProperty, body []byte) (int32, []HTTPProperty, []byte)
}

type RankingExchange func(method, rawURL string, body []byte) (int32, []byte)

const (
	MaxHTTPBodyBytes  = 8 << 20
	MaxHTTPProperties = 128
	MaxHTTPNameBytes  = 4096
)
