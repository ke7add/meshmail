package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"meshmail/core"
)

// callGroup is a list of callsigns under a name of the owner's, such as "Net",
// to write to all of them without typing each. It stays on this computer.
type callGroup struct {
	Name  string   `json:"name"`
	Calls []string `json:"calls"`
}

const maxGroups, maxGroupName = 40, 24

// SaveGroup saves a list of callsigns. was is the name of the one it replaces,
// or empty for a new one. An empty name removes that one.
func (a *App) SaveGroup(was, name string, calls []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	find := func(name string) int {
		return slices.IndexFunc(a.set.Groups, func(g callGroup) bool { return strings.EqualFold(g.Name, name) })
	}
	at := -1
	if was != "" {
		if at = find(was); at < 0 {
			return fmt.Errorf("There is no saved group %q any more.", was)
		}
	}
	next := slices.Clone(a.set.Groups)
	if name = strings.Join(strings.Fields(name), " "); name == "" {
		if at < 0 {
			return errors.New("Give the group a name, such as Net.")
		}
		next = slices.Delete(next, at, at+1)
	} else {
		g, err := newGroup(name, calls)
		if err != nil {
			return err
		}
		if i := find(name); i >= 0 && i != at {
			return fmt.Errorf("There is a group named %s already. Choose another name.", a.set.Groups[i].Name)
		}
		if at >= 0 {
			next[at] = g
		} else if next = append(next, g); len(next) > maxGroups {
			return fmt.Errorf("You can save %d groups at most. Remove one first.", maxGroups)
		}
		slices.SortFunc(next, func(a, b callGroup) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	old := a.set.Groups
	a.set.Groups = next
	if err := a.save(); err != nil {
		a.set.Groups = old
		return fmt.Errorf("The group could not be saved: %w", err)
	}
	return nil
}

func newGroup(name string, calls []string) (callGroup, error) {
	g := callGroup{Name: name}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxGroupName {
		return g, fmt.Errorf("A group's name can have %d characters at most.", maxGroupName)
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r == ',' || r == ';' || !unicode.IsPrint(r) }) {
		return g, errors.New("A group's name cannot have commas or semicolons.")
	}
	if _, err := core.ParseAddr(name); err == nil {
		return g, errors.New("That name could be a callsign. Choose another, such as Net.")
	}
	for _, c := range calls {
		s := ""
		if addr, err := core.ParseAddr(c); err == nil {
			s = addr.String()
		} else if s, _, _ = core.CheckOutside(c, "x"); s == "" { // on APRS there may be letters after the dash
			return g, fmt.Errorf("Check the callsign %.20q: %w.", c, err)
		}
		if !slices.Contains(g.Calls, s) {
			g.Calls = append(g.Calls, s)
		}
	}
	if len(g.Calls) < 2 || len(g.Calls) > core.MaxGroup {
		return g, fmt.Errorf("A group has 2 to %d callsigns.", core.MaxGroup)
	}
	return g, nil
}
