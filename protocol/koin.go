package protocol

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// InitialKOIN is the virtual starting balance used by the original ARAM model.
const InitialKOIN = 9999

// KTF Demon Hunter offers these seven prices in KOIN. Its CASH command selects
// the separate virtual phone-bill payment method.
var demonKOINPrices = map[string]int{
	"00635C002": 1, "00635C003": 2, "00635C004": 3, "00635C005": 5,
	"00635C006": 10, "00635C007": 20, "00635C008": 29,
}

type KOINRequest struct {
	Product  string
	Price    int
	Purchase bool
}

func KOINPrice(product string) int {
	return demonKOINPrices[product]
}

// ParseKOIN recognizes the shopping client's unframed writes. A prefix of a
// known command stays pending until the complete product and price arrive.
// Other games retain their existing modeled billing acknowledgements.
func ParseKOIN(frame []byte) (request KOINRequest, incomplete bool, err error) {
	command := string(frame)
	const check = "CKN_C|0|demon|"
	const pay = "CKN_U|0|demon|"
	if strings.HasPrefix(check, command) || strings.HasPrefix(pay, command) {
		return request, true, nil
	}
	var prefix string
	switch {
	case strings.HasPrefix(command, check):
		prefix = check + "0|"
	case strings.HasPrefix(command, pay):
		prefix = pay + "05590091|"
		request.Purchase = true
	default:
		return request, false, nil
	}
	if len(command) > len(prefix)+len("00635C008|29.00") {
		return KOINRequest{}, false, ErrInvalidFrame
	}
	for product, price := range demonKOINPrices {
		expected := prefix + product
		if request.Purchase {
			expected += "|" + strconv.Itoa(price) + ".00"
		}
		if command == expected {
			request.Product, request.Price = product, price
			return request, false, nil
		}
		if strings.HasPrefix(expected, command) {
			return KOINRequest{}, true, nil
		}
	}
	return KOINRequest{}, false, ErrInvalidFrame
}

func (r KOINRequest) Response(balance int) []byte {
	body := "SKN_U|0|"
	if !r.Purchase {
		body = "SKN_C|0|" + strconv.Itoa(balance) + "|"
	}
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(body))), body...)
}
