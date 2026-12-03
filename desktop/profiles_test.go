//go:build windows || linux || darwin

package desktop

import (
	"sync"
	"testing"
)

func TestConcurrentHandsetProfileCreation(t *testing.T) {
	dir := t.TempDir()
	open := func() *Session {
		t.Helper()
		s, err := Open(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b := open(), open()
	type result struct {
		handset *Session
		err     error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, handset := range []*Session{a, b} {
		workers.Go(func() {
			<-start
			selected, err := handset.SelectProfile("내 폰", true)
			results <- result{selected, err}
		})
	}
	close(start)
	workers.Wait()
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || second.err == nil {
		t.Fatalf("expected one profile owner: %v, %v", first.err, second.err)
	}
	winner, other := first.handset, a
	if winner == a {
		other = b
	}
	if _, err := other.SelectProfile("내 폰", false); err == nil {
		t.Fatal("used another session's active profile")
	}
	if _, err := other.SelectProfile(" ", true); err == nil {
		t.Fatal("accepted an empty profile")
	}
	if err := winner.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := winner.SelectProfile("closed", true); err == nil {
		t.Fatal("closed handset claimed a number")
	}
	if temp := open(); temp.Number == winner.Number {
		t.Fatal("temporary handset received an offline profile's number")
	}
	secondProfile, err := other.SelectProfile("친구 폰", true)
	if err != nil || secondProfile != other {
		t.Fatalf("save temporary number: %v", err)
	}
	thirdProfile, err := other.SelectProfile("세 번째 폰", true)
	if err != nil {
		t.Fatal(err)
	}
	defer thirdProfile.Close()
	if thirdProfile.Number == other.Number {
		t.Fatal("new profile overwrote original profile")
	}
	reopened, err := thirdProfile.SelectProfile("내 폰", false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	profiles, err := reopened.Profiles()
	if err != nil || len(profiles) != 3 || profiles["내 폰"] != winner.Number || reopened.Number != winner.Number || profiles["친구 폰"] != other.Number {
		t.Fatalf("profiles %v, selected %q: %v", profiles, reopened.Number, err)
	}
}
