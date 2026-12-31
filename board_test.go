package main

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

func TestBoardInPractice(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA","speed":20,"role":1}`)
	wait(t, "home", 20*time.Second, func() bool { return a.State("").Me.Home.String() != "" })
	find := func(cloud string) *core.BoardView {
		for _, b := range a.State("").Boards.Boards {
			if b.Cloud.String() == cloud {
				return &b
			}
		}
		return nil
	}
	if err := a.Board(boardAction{Action: "get", Cloud: strings.ToLower(practiceBoardAt)}); err != nil {
		t.Fatal(err)
	}
	wait(t, "titles", 40*time.Second, func() bool { b := find(practiceBoardAt); return b != nil && len(b.Posts) == 2 })
	if err := a.Board(boardAction{Action: "read", Cloud: practiceBoardAt, N: find(practiceBoardAt).Posts[1].N}); err != nil {
		t.Fatal(err)
	}
	wait(t, "bulletin", 40*time.Second, func() bool { return find(practiceBoardAt).Posts[1].Have })
	if err := a.Board(boardAction{Action: "post", Cloud: practiceBoardAt, Thread: 1, Days: 7, Title: "Hi", Body: "a\r\nb"}); err != nil {
		t.Fatal(err)
	}
	wait(t, "posted", 60*time.Second, func() bool { m := a.State("").Boards.Mine; return len(m) == 1 && m[0].Status == core.Delivered })

	// This station's own board.
	if find("W7AAA") != nil {
		t.Fatal("a new cloud's board starts on")
	}
	if a.Change([]byte(`{"board":{"on":true,"threads":[{"name":"General","on":true},{"name":"general","on":true}]}}`)) == nil {
		t.Fatal("two threads with one name")
	}
	if err := a.Change([]byte(`{"board":{"on":true,"approve":true,"threads":[{"name":"Bend","on":true}]}}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.Board(boardAction{Action: "post", Cloud: "W7AAA", Thread: 1, Days: 7, Title: "Mine", Body: "x"}); err != nil {
		t.Fatal(err)
	}
	if b := find("W7AAA"); b == nil || !b.Own || len(b.Posts) != 1 || b.Threads[0].Name != "Bend" {
		t.Fatalf("%+v", b)
	}
	// Kept over a restart of the program, and hidden once this is no cloud.
	a.mu.Lock()
	a.stop()
	err := a.start()
	a.mu.Unlock()
	if b := find("W7AAA"); err != nil || b == nil || len(b.Posts) != 1 || len(find(practiceBoardAt).Posts) < 2 {
		t.Fatal(err, b)
	}
	if err := a.Change([]byte(`{"role":0}`)); err != nil || find("W7AAA") != nil {
		t.Fatal("a plain station has a board: ", err)
	}
}
