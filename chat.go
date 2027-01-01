package main

import (
	"errors"
	"strings"
	"time"

	"meshmail/core"
)

// Chat does what the Chat screen asks for: join, leave, say or clear.
func (a *App) Chat(action, text string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.do(func(e *engine) error {
		switch action {
		case "join":
			a.chatting = true
			e.node.ChatJoin(false)
		case "leave":
			a.chatting = false
			e.node.ChatLeave()
		case "say":
			if err := e.node.ChatSend(text); err != nil {
				return err
			}
			a.chatting = true
		case "clear":
			e.node.ChatClear()
		default:
			return errors.New("Unknown action.")
		}
		return nil
	})
}

// startChat sets a new station's chat up, and brings it back into the chat if
// a change of settings took it out.
func (a *App) startChat(n *core.Node) {
	n.SetChat(a.set.Chat)
	if a.chatting {
		n.ChatJoin(true)
	}
}

// practiceChat puts a made-up friend into the chat. It answers real people
// only, and not more than one line in ten seconds.
func (e *engine) practiceChat(p *practiceStation) {
	if p.Role != core.Client {
		return
	}
	n, k, last := p.node, 0, time.Time{}
	n.OnChat = func(from core.Addr, text string) {
		now := e.loop.Now()
		for _, s := range e.stations {
			if s.Call == from.String() {
				return
			}
		}
		if now.Sub(last) < 10*time.Second {
			return
		}
		last = now
		say := practiceTalk[k%len(practiceTalk)]
		k++
		e.loop.After(4*time.Second, func() {
			if p.node == n {
				n.ChatSend(strings.ReplaceAll(say, "@", from.String()))
			}
		})
	}
	n.ChatJoin(false)
}

var practiceTalk = []string{
	"Hello @, good copy here. I am a made-up station, so type whatever you like.",
	"Got that, @. When a cloud passes your line on, it says so under it.",
	"Good copy, @. Under your line you can see that I got it.",
	"Still here, @. On a real radio, keep lines short and leave gaps, so that others get in.",
	"Roger, @. 73!",
}
