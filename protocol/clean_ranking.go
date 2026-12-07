package protocol

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// IsRankingPageURL identifies game browser destinations served inside the handset.
func IsRankingPageURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	endpoint := matchRankingEndpoint(u)
	return endpoint == cleanView || endpoint == cleanUpdate
}

// RankingPage describes the contents of a reconstructed handset browser page.
type RankingPage struct {
	Title    string
	Sections []RankingSection
}

type RankingSection struct {
	Label string
	Lines []string
}

func cleanRanking(entries []RankingEntry, method string, u *url.URL, endpoint rankingEndpoint) ([]RankingEntry, []byte, int32) {
	if method != "GET" {
		return entries, nil, 405
	}
	q, err := url.ParseQuery(u.RawQuery)
	phone := q.Get("phone")
	if err != nil || len(q["gameid"]) != 1 || q.Get("gameid") != "clean" || len(q["phone"]) != 1 || !validPhone(phone) {
		return entries, nil, 400
	}
	mode := q.Get("mode")
	if endpoint == cleanUpdate {
		score, ok := numericField(q, "score")
		if !ok || score > 1<<31-1 || len(q["score"]) != 1 || len(q["mode"]) != 1 || (mode != "easy" && mode != "middle" && mode != "hard") {
			return entries, nil, 400
		}
		entries, ok = recordBest(entries, RankingEntry{Board: "clean/" + mode, Player: phone, Score: score})
		if !ok {
			return entries, nil, 503
		}
	}
	page := RankingPage{Title: "검정고무신 청소시간 랭킹"}
	for _, difficulty := range []struct{ key, label string }{{"easy", "쉬움"}, {"middle", "보통"}, {"hard", "어려움"}} {
		rows := boardRows(entries, "clean/"+difficulty.key)
		section := RankingSection{Label: difficulty.label}
		for i, row := range rows {
			if i >= 5 && row.Player != phone {
				continue
			}
			line := fmt.Sprintf("%d위  %s  %d점", i+1, row.Player, row.Score)
			if row.Player == phone {
				line += " (나)"
			}
			section.Lines = append(section.Lines, line)
		}
		if len(rows) == 0 {
			section.Lines = []string{"등록된 기록이 없습니다."}
		}
		if endpoint == cleanUpdate && mode == difficulty.key {
			page.Sections = append([]RankingSection{section}, page.Sections...)
		} else {
			page.Sections = append(page.Sections, section)
		}
	}
	body, _ := json.Marshal(page)
	return entries, body, 200
}
