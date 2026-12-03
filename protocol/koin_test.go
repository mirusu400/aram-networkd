package protocol

import (
	"fmt"
	"testing"
)

func TestKOINWaitsForCompleteDemonHunterFrames(t *testing.T) {
	for i, price := range []int{1, 2, 3, 5, 10, 20, 29} {
		product := fmt.Sprintf("00635C00%d", i+2)
		for _, frame := range []string{"CKN_C|0|demon|0|" + product, fmt.Sprintf("CKN_U|0|demon|05590091|%s|%d.00", product, price)} {
			for split := 1; split <= len(frame); split++ {
				r, err := ExchangeSocket("222.237.78.175", 10020, 0, "", []byte(frame[:split]), nil, 128, 128)
				if err != nil || (split < len(frame) && r.Consumed != 0) || (split == len(frame) && (r.Consumed != split || len(r.Response) == 0)) {
					t.Fatalf("%s split %d: %#v %v", frame, split, r, err)
				}
			}
		}
	}
}
