package protocol

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	welusiaBoard      = "welusia"
	pristonBoard      = "priston"
	maxRankingEntries = 1024
)

// RankingEntry holds a personal best on a machine-local scoreboard. Entries are
// ordered by board and player for deterministic save states and tie-breaking.
type RankingEntry struct {
	Board      string
	Player     string
	Score      int64
	Experience int64
}

// ValidRankingEntries validates the bounded, ordered contents of a persisted board.
func ValidRankingEntries(entries []RankingEntry) bool {
	if len(entries) > maxRankingEntries {
		return false
	}
	for i, entry := range entries {
		if entry.Score < 0 || entry.Experience < 0 {
			return false
		}
		switch entry.Board {
		case welusiaBoard, "clean/easy", "clean/middle", "clean/hard":
			if !validPhone(entry.Player) || entry.Experience != 0 {
				return false
			}
		case KartRanking, ThiefRanking, KafraRanking:
			if !validPhone(entry.Player) || entry.Score > 0x7fffffff || entry.Experience > 0x7fffffff || (entry.Board != KafraRanking && entry.Experience != 0) {
				return false
			}
		case pristonBoard:
			if len(entry.Player) != 64 || strings.Trim(entry.Player, "0123456789abcdef") != "" {
				return false
			}
		default:
			return false
		}
		if i > 0 && (entries[i-1].Board > entry.Board ||
			(entries[i-1].Board == entry.Board && entries[i-1].Player >= entry.Player)) {
			return false
		}
	}
	return true
}

func validPhone(player string) bool {
	return len(player) > 0 && len(player) <= 20 && strings.Trim(player, "0123456789") == ""
}

type rankingEndpoint uint8

const (
	noRanking rankingEndpoint = iota
	welusiaUpdate
	welusiaView
	pristonReport
	cleanUpdate
	cleanView
)

func matchRankingEndpoint(u *url.URL) rankingEndpoint {
	if u.Scheme != "http" || u.User != nil || u.Fragment != "" ||
		(u.Port() != "" && u.Port() != "80") {
		return noRanking
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.game4263.com":
		if u.Query().Get("gameid") != "clean" {
			return noRanking
		}
		switch u.EscapedPath() {
		case "/wap/ranking/score.php":
			return cleanUpdate
		case "/wap/ranking/score_show.php":
			return cleanView
		}
	case "wrs.welus.com":
		switch u.EscapedPath() {
		case "/game/updaterank.asp":
			return welusiaUpdate
		case "/game/viewrank.asp":
			return welusiaView
		}
	case "www.dadumbi.com":
		if u.EscapedPath() == "/nate_pte/rank.php" {
			return pristonReport
		}
	}
	return noRanking
}

// IsLocalHTTPURL reports whether this exact HTTP destination has a modeled server.
func IsLocalHTTPURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && matchRankingEndpoint(u) != noRanking
}

// ResolveRankingRequest is the same wire protocol used by the offline model
// and a shared server. It never mutates entries supplied by the caller.
func ResolveRankingRequest(entries []RankingEntry, method, rawURL string, payload []byte) ([]RankingEntry, []byte, int32) {
	u, err := url.Parse(rawURL)
	if err != nil || matchRankingEndpoint(u) == noRanking {
		return entries, nil, 404
	}
	endpoint := matchRankingEndpoint(u)
	var body string
	var code int32
	switch endpoint {
	case cleanUpdate, cleanView:
		return cleanRanking(entries, method, u, endpoint)
	case pristonReport:
		entries, body, code = pristonRanking(entries, method, u)
	default:
		entries, body, code = welusiaRanking(entries, method, payload, endpoint)
		// The SKT POST stream reader consumes an HTTP header inside the
		// response payload and decodes the bytes after its blank line.
		body = fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	return entries, []byte(body), code
}

// A lower clear time wins in Welusia. Priston Tale ranks first by level,
// then by experience. Equal records are ordered by their stable player key.
func betterRecord(a, b RankingEntry) bool {
	if a.Board == welusiaBoard {
		return a.Score < b.Score
	}
	if a.Score == b.Score {
		return a.Experience > b.Experience
	}
	return a.Score > b.Score
}

func recordBest(entries []RankingEntry, entry RankingEntry) ([]RankingEntry, bool) {
	i := sort.Search(len(entries), func(i int) bool {
		return entries[i].Board > entry.Board || entries[i].Board == entry.Board && entries[i].Player >= entry.Player
	})
	if i < len(entries) && entries[i].Board == entry.Board && entries[i].Player == entry.Player {
		if betterRecord(entry, entries[i]) {
			entries = slices.Clone(entries)
			entries[i] = entry
		}
		return entries, true
	}
	if len(entries) == maxRankingEntries {
		return entries, false
	}
	return slices.Insert(slices.Clone(entries), i, entry), true
}

func boardRows(entries []RankingEntry, board string) []RankingEntry {
	var rows []RankingEntry
	for _, row := range entries {
		if row.Board == board {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return betterRecord(rows[i], rows[j]) })
	return rows
}

func numericField(form url.Values, name string) (int64, bool) {
	value, err := strconv.ParseInt(form.Get(name), 10, 64)
	return value, err == nil && value >= 0
}

func welusiaRanking(entries []RankingEntry, method string, payload []byte, endpoint rankingEndpoint) ([]RankingEntry, string, int32) {
	if method != "POST" {
		return entries, "1", 405
	}
	if len(payload) > 2048 {
		return entries, "1", 400
	}
	form, err := url.ParseQuery(string(payload))
	phone := form.Get("phonenumber")
	if err != nil || form.Get("gamename") != welusiaBoard || form.Get("order") != "a" || !validPhone(phone) {
		return entries, "1", 400
	}
	if endpoint == welusiaUpdate {
		score, ok := numericField(form, "score")
		if !ok {
			return entries, "1", 400
		}
		updated, ok := recordBest(entries, RankingEntry{Board: welusiaBoard, Player: phone, Score: score})
		if !ok {
			return entries, "1", 503
		}
		return updated, "0", 200
	}
	count, ok := numericField(form, "count")
	if !ok || count == 0 {
		return entries, "1", 400
	}
	board := boardRows(entries, welusiaBoard)
	limit := min(count, int64(len(board)))
	var body strings.Builder
	fmt.Fprintf(&body, "0|%d", limit)
	personal := "|1"
	for i, row := range board {
		if int64(i) >= limit && row.Player != phone {
			continue
		}
		fields := fmt.Sprintf("|%d|%s|%d", i+1, row.Player, row.Score)
		if int64(i) < limit {
			body.WriteString(fields)
		}
		if row.Player == phone {
			personal = "|0" + fields
		}
	}
	body.WriteString(personal)
	return entries, body.String(), 200
}

func pristonRanking(entries []RankingEntry, method string, u *url.URL) ([]RankingEntry, string, int32) {
	if method != "GET" {
		return entries, "", 405
	}
	form, err := url.ParseQuery(u.RawQuery)
	level, levelOK := numericField(form, "level")
	exp, expOK := numericField(form, "exp")
	phone, player := form.Get("p_num"), form.Get("id")
	if err != nil || !levelOK || !expOK || !validPhone(phone) || player == "" || len(player) > 128 {
		return entries, "", 400
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(phone+"\x00"+player)))
	entry := RankingEntry{Board: pristonBoard, Player: key, Score: level, Experience: exp}
	updated, ok := recordBest(entries, entry)
	if !ok {
		return entries, "", 503
	}
	for _, row := range updated {
		if row.Board == pristonBoard && row.Player == key {
			entry = row
			break
		}
	}
	rank := 1
	for _, row := range updated {
		if row.Board == pristonBoard && (betterRecord(row, entry) || row.Score == entry.Score && row.Experience == entry.Experience && row.Player < entry.Player) {
			rank++
		}
	}
	// Report.dbConNgetRank displays the returned text, rejecting bodies of four
	// bytes or fewer. A five-digit decimal position fits this contract.
	return updated, fmt.Sprintf("%05d", rank), 200
}
