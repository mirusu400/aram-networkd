package protocol

import "testing"

func TestNurseRequestBoundaries(t *testing.T) {
	for _, tc := range []struct {
		kind string
		data []byte
	}{
		{NurseBilling, []byte("CASH|0|nurse2|04490075|00027B4C001|500|474124298|0")},
		{NurseGifts, nurseFrame("GG\t0100\tnurse2")},
		{NurseGifts, nurseFrame("SG\t0100\tnurse2\t0101\t5")},
	} {
		for i := range len(tc.data) {
			_, n, err := ParseNurse(tc.kind, tc.data[:i])
			if err != nil || n != 0 {
				t.Fatalf("%s incomplete at %d: %d, %v", tc.kind, i, n, err)
			}
		}
		if _, n, err := ParseNurse(tc.kind, tc.data); err != nil || n != len(tc.data) {
			t.Fatalf("%s complete: %d, %v", tc.kind, n, err)
		}
	}
	for _, body := range []string{"SG\t123\tnurse2\t321\t0", "SG\t123\tnurse2\tbad\t1", "SG\t123\tnurse2\t321\t9999999999", "GG\t123\tother"} {
		if _, _, err := ParseNurse(NurseGifts, nurseFrame(body)); err == nil {
			t.Fatal("accepted invalid gift", body)
		}
	}
	if _, _, err := ParseNurse(NurseBilling, []byte("CASH|0|nurse2|04490075|00027B4C001|5|42|0")); err == nil {
		t.Fatal("accepted mismatched product price")
	}
}
