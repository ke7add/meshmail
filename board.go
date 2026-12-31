package main

import (
	"errors"
	"fmt"
	"strings"

	"meshmail/core"
)

// boardAction is what the Bulletins screen asks for.
type boardAction struct {
	Action string // get, read, post, withdraw; for the board's owner: approve, reject, remove, block, unblock
	Cloud  string
	N      uint32
	ID     string
	Call   string
	Thread byte
	Days   int
	Title  string
	Body   string
}

func (a *App) Board(q boardAction) error {
	addr := func(s string) (core.Addr, error) {
		c, err := core.ParseAddr(s)
		if err != nil {
			err = fmt.Errorf("Check the callsign: %w.", err)
		}
		return c, err
	}
	var cloud, who core.Addr
	var id core.MailID
	var err error
	switch q.Action {
	case "get", "read", "post":
		cloud, err = addr(q.Cloud)
	case "withdraw", "approve", "reject":
		err = id.Parse(q.ID)
	case "block", "unblock":
		who, err = addr(q.Call)
	case "remove":
	default:
		err = errors.New("Unknown action.")
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.do(func(e *engine) error {
		switch q.Action {
		case "get":
			return e.node.BoardGet(cloud)
		case "read":
			return e.node.BoardRead(cloud, q.N)
		case "post":
			return e.node.BoardPost(cloud, q.Thread, q.Days, q.Title, strings.ReplaceAll(q.Body, "\r\n", "\n"))
		case "withdraw":
			return e.node.BoardWithdraw(id)
		}
		return e.node.BoardOwner(q.Action, q.N, id, who)
	})
}

// practiceBoard puts a board on one of the made-up clouds, so there is one
// to try before anybody near has theirs.
func (e *engine) practiceBoard(p *practiceStation) {
	if p.Call != practiceBoardAt {
		return
	}
	c := core.DefaultBoard()
	c.On, c.Approve = true, false
	c.Threads[1] = core.BoardThread{Name: "Weather", On: true}
	n := p.node
	if n.SetBoard(c) != nil || len(n.Boards().Boards) == 0 || len(n.Boards().Boards[0].Posts) > 0 {
		return
	}
	n.BoardPost(n.Cfg.Call, 1, 30, "Welcome to the practice board", "This cloud and everyone on it are made up. Post a bulletin here to see how it works: nothing leaves this computer.")
	n.BoardPost(n.Cfg.Call, 2, 7, "Net on Wednesday evening", "The made-up weather net meets on Wednesday at 7 PM. Bring a rain gauge reading.")
}

const practiceBoardAt = "QR1VAL"
