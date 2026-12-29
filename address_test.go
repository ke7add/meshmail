package main

import "testing"

func TestUpdateURL(t *testing.T) {
	const gh = "https://github.com/w7aaa/meshmail/releases/latest/download/"
	for in, want := range map[string]string{
		"": "", "github.com/w7aaa/meshmail": gh, "https://github.com/w7aaa/meshmail/": gh, "https://github.com/w7aaa/meshmail.git": gh,
		" https://github.com/w7aaa/meshmail/releases/tag/v0.2.1 ": gh, gh: gh,
		"https://example.org/files": "https://example.org/files/",
		"http://example.org/":       "error", "https://github.com/w7aaa": "error", "https://": "error", "https://a:b@example.org/": "error", "https://example.org/?x=1": "error",
	} {
		got, err := updateURL(in)
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%q gave %q, want %q", in, got, want)
		}
	}
}
