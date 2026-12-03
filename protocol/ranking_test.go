package protocol

import "testing"

func TestWelusiaRankingWireResponses(t *testing.T) {
	const prefix = "http://wrs.welus.com/game/"
	const form = "gamename=welusia&order=a&phonenumber=01100000000&"
	var board []RankingEntry
	for _, tc := range []struct {
		path, body, reply string
		code              int32
	}{
		{"updaterank.asp", form + "score=23", "Content-Length: 1\r\n\r\n0", 200},
		{"updaterank.asp", form + "score=-1", "Content-Length: 1\r\n\r\n1", 400},
		{"updaterank.asp", form + "score=45", "Content-Length: 1\r\n\r\n0", 200},
		{"viewrank.asp", form + "count=5", "Content-Length: 39\r\n\r\n0|1|1|01100000000|23|0|1|01100000000|23", 200},
	} {
		next, body, status := ResolveRankingRequest(board, "POST", prefix+tc.path, []byte(tc.body))
		if status != tc.code || string(body) != tc.reply || !ValidRankingEntries(next) {
			t.Fatalf("%s: %d %q %+v", tc.path, status, body, next)
		}
		board = next
	}
}

func TestLocalPristonRankingOrderAndEndpointIsolation(t *testing.T) {
	var entries []RankingEntry
	const endpoint = "http://www.dadumbi.com/nate_pte/rank.php"
	for _, test := range []struct{ query, rank string }{
		{"?p_num=1&id=A&level=2&exp=3", "00001"},
		{"?p_num=2&id=B&level=2&exp=6", "00001"},
		{"?p_num=3&id=C&level=3&exp=0", "00001"},
		{"?p_num=1&id=A&level=1&exp=10", "00003"},
		{"?p_num=1&id=A&level=2&exp=9", "00002"},
	} {
		next, body, code := ResolveRankingRequest(entries, "GET", endpoint+test.query, nil)
		entries = next
		if code != 200 || string(body) != test.rank {
			t.Fatalf("report rank = %d %q, want %s", code, body, test.rank)
		}
	}
	for _, raw := range []string{"https://www.dadumbi.com/nate_pte/rank.php", endpoint + "x", "http://elsewhere.invalid/nate_pte/rank.php", "http://www.dadumbi.com:8080/nate_pte/rank.php"} {
		if IsLocalHTTPURL(raw) {
			t.Fatalf("unexpected handler for %s", raw)
		}
	}
}
