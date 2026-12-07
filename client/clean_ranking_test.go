package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirusu400/aram-networkd/protocol"
	"github.com/mirusu400/aram-networkd/server"
)

func TestCleanRankingUsesHandsetIdentityAndPersistsByDifficulty(t *testing.T) {
	const base = "http://www.game4263.com/wap/ranking/"
	path := filepath.Join(t.TempDir(), "ranking.json")
	open := func() *httptest.Server {
		handler, err := server.New(path, "99")
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(handler)
		t.Cleanup(s.Close)
		return s
	}
	service := open()
	request := func(number, target string, want int32) protocol.RankingPage {
		t.Helper()
		exchange, err := NewRankingExchange(service.URL, number)
		if err != nil {
			t.Fatal(err)
		}
		code, body := exchange(http.MethodGet, base+target, nil)
		if code != want {
			t.Fatalf("%s status %d, want %d", target, code, want)
		}
		var page protocol.RankingPage
		if want == 200 {
			if err := json.Unmarshal(body, &page); err != nil || len(page.Sections) != 3 {
				t.Fatalf("page %s, error %v", body, err)
			}
		}
		return page
	}
	const update = "score.php?gameid=clean&phone=0110000000&mode="
	const view = "score_show.php?gameid=clean&phone=0110000000"
	request("9901", update+"easy&score=120", 200)
	request("9901", update+"easy&score=9", 200)
	request("9902", update+"easy&score=207", 200)
	request("9902", update+"hard&score=19", 200)
	request("9902", update+"easy&score=-1", 400)
	request("9902", view+"&phone=123", 400)
	request("9902", "score_show.php?gameid=another&phone=123", 404)
	service.Close()
	service = open()
	p := request("9901", view, 200)
	if got := strings.Join(p.Sections[0].Lines, "\n"); got != "1위  9902  207점\n2위  9901  120점 (나)" {
		t.Fatalf("easy board %q", got)
	}
	if got := p.Sections[1].Lines[0]; got != "등록된 기록이 없습니다." {
		t.Fatal(got)
	}
	if got := p.Sections[2].Lines[0]; got != "1위  9902  19점" {
		t.Fatal(got)
	}
}
