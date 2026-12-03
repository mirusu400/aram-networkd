//go:build windows || linux || darwin

package desktop

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/internal/filelock"
)

const batchSize = 8

func request(handler http.Handler, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return w
}

func writeBatch(t *testing.T, session *Session, first int) {
	t.Helper()
	for i := first; i < first+batchSize; i++ {
		player := fmt.Sprintf("010%08d", i)
		rank := request(session.Handler, "/v1/wrs.welus.com/game/updaterank.asp", "gamename=welusia&order=a&score=1&phonenumber="+player)
		if rank.Code != 200 || !strings.HasSuffix(rank.Body.String(), "\r\n\r\n0") {
			t.Fatalf("write rank %s = %d, %q", player, rank.Code, rank.Body)
		}
		send := fmt.Sprintf("/v1/sms/send?number=%s&to=99&id=%032x", session.Number, i)
		if sms := request(session.Handler, send, player); sms.Code != 204 {
			t.Fatalf("send message %d: %d", i, sms.Code)
		}
	}
}

func TestDesktopWorker(t *testing.T) {
	dir := os.Getenv("ARAM_TEST_DESKTOP_CHILD_DIR")
	if dir == "" {
		t.Skip("subprocess helper")
	}
	s, err := Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(s.Number)
	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() || in.Text() != "write" {
		t.Fatal("missing write command")
	}
	writeBatch(t, s, 0)
	fmt.Println("written")
	if !in.Scan() || in.Text() != "interrupt" {
		t.Fatal("missing interrupt command")
	}
	// Stop between the two renames of an update, retaining both the database
	// lock and the handset slot until the parent kills this process.
	path := filepath.Join(dir, "aram-rankings.json")
	lock, err := filelock.Try(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	in.Scan()
	runtime.KeepAlive(s)
	runtime.KeepAlive(lock)
}

func TestDesktopProcessesShareStoresAndRecoverAfterCrash(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDesktopWorker$")
	hideChildWindow(cmd)
	cmd.Env = append(os.Environ(), "ARAM_TEST_DESKTOP_CHILD_DIR="+dir)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	out := bufio.NewScanner(stdout)
	expect := func(line string) {
		t.Helper()
		if !out.Scan() || out.Text() != line {
			t.Fatalf("child output = %q, %v, expected %q", out.Text(), out.Err(), line)
		}
	}
	command := func(line string) {
		t.Helper()
		if _, err := io.WriteString(stdin, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	expect(networkd.DefaultSubscriberNumber)
	if occupied, err := Open(dir, networkd.DefaultSubscriberNumber); err == nil {
		occupied.Close()
		t.Fatal("reserved a number held by another process")
	}
	next, err := Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if next.Number != "01012341235" {
		t.Fatalf("second handset = %q", next.Number)
	}
	command("write")
	writeBatch(t, next, batchSize)
	expect("written")
	command("interrupt")
	expect("locked")
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	reopened, err := Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Number != networkd.DefaultSubscriberNumber {
		t.Fatalf("did not reclaim crashed handset: %q", reopened.Number)
	}
	view := request(reopened.Handler, "/v1/wrs.welus.com/game/viewrank.asp", "gamename=welusia&order=a&phonenumber=1&count=32")
	if view.Code != 200 {
		t.Fatalf("read recovered rankings: %d", view.Code)
	}
	received := make(map[string]string)
	for i := range 2 * batchSize {
		player := fmt.Sprintf("010%08d", i)
		if !strings.Contains(view.Body.String(), "|"+player+"|1") {
			t.Fatalf("missing ranking %q after recovery: %s", player, view.Body)
		}
		msg := request(next.Handler, "/v1/sms/peek?number=99", "")
		if msg.Code != 200 {
			t.Fatalf("peek %d = %d", i, msg.Code)
		}
		received[msg.Body.String()] = msg.Header().Get("Aram-Sms-Sender")
		if ack := request(reopened.Handler, "/v1/sms/ack?number=99&id="+msg.Header().Get("Aram-Sms-Id"), ""); ack.Code != 204 {
			t.Fatalf("ack %d = %d", i, ack.Code)
		}
	}
	for i := range 2 * batchSize {
		want := networkd.DefaultSubscriberNumber
		if i >= batchSize {
			want = next.Number
		}
		if player := fmt.Sprintf("010%08d", i); received[player] != want {
			t.Fatalf("message %s sender = %q, want %q", player, received[player], want)
		}
	}
	if w := request(reopened.Handler, "/v1/sms/peek?number=99", ""); w.Code != 204 {
		t.Fatalf("extra message after acknowledgements: %d", w.Code)
	}
}

func TestDesktopExplicitNumberAndIdempotentClose(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir, "+123"); err == nil {
		t.Fatal("accepted invalid virtual handset")
	}
	path := filepath.Join(dir, "aram-rankings.json")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	const number = "00012"
	if _, err := Open(dir, number); err == nil {
		t.Fatal("opened corrupt database")
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := Open(dir, number)
	if err != nil {
		t.Fatal(err)
	}
	if first.Number != number {
		t.Fatalf("number = %q", first.Number)
	}
	if _, err := Open(dir, number); err == nil {
		t.Fatal("two sessions reserved the same handset")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(dir, number)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, number); err == nil {
		t.Fatal("first session released a later reservation")
	}
}
