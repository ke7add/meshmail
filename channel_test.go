package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"meshmail/release"
)

// hub is a pretend GitHub project. Like the real one, its "latest" address
// leads to the newest release that is not a pre-release.
type hub struct {
	key      ed25519.PrivateKey
	releases []hubRelease
	asked    []string
}

type hubRelease struct {
	v          string
	pre, draft bool
	bare       bool // the files are not up yet
}

func (g *hub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.asked = append(g.asked, r.URL.String())
	files := site{}
	var list []map[string]any
	stable := ""
	for _, x := range g.releases {
		assets := []map[string]string{}
		b := []byte("program " + x.v)
		s, _ := json.Marshal(release.List{App: "meshmail", Version: x.v, Expires: time.Now().AddDate(0, 0, 5), Files: map[string]release.File{
			runtime.GOOS + "-" + runtime.GOARCH: {Name: "meshmail-" + x.v, Size: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}}})
		e := release.Envelope{Signed: s}
		e.Sign(g.key)
		if !x.bare {
			assets = append(assets, map[string]string{"name": release.ListName})
			d := "/me/mine/releases/download/v" + x.v + "/"
			files[d+release.ListName], _ = json.Marshal(e)
			files[d+"meshmail-"+x.v] = b
			if stable == "" && !x.pre && !x.draft {
				stable = d
			}
		}
		list = append(list, map[string]any{"tag_name": "v" + x.v, "prerelease": x.pre, "draft": x.draft, "assets": assets})
	}
	if r.URL.Host == "api.github.com" && r.URL.Path == "/repos/me/mine/releases" {
		b, _ := json.Marshal(list)
		return site{r.URL.Path: b}.RoundTrip(r)
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/me/mine/releases/latest/download/"); ok && stable != "" {
		files[r.URL.Path] = files[stable+rest]
	}
	return files.RoundTrip(r)
}

func newHub(t *testing.T) (*Updater, *hub, chan bool) {
	pub, key, _ := ed25519.GenerateKey(nil)
	g := &hub{key: key}
	done := make(chan bool, 1)
	t.Setenv(childEnv, "1")
	u := NewUpdater(t.TempDir(), func() { done <- true })
	u.trust, _ = release.ParseTrust([]byte(`{"url":"https://github.com/me/mine","threshold":1,"keys":["` + base64.StdEncoding.EncodeToString(pub) + `"]}`))
	u.client = &http.Client{Transport: g}
	u.SetURL("")
	return u, g, done
}

func TestStableAndTesting(t *testing.T) {
	u, g, done := newHub(t)
	check := func(found, back string) {
		t.Helper()
		if err := u.Check(); err != nil || u.View().Found != found || u.View().Back != back {
			t.Fatalf("%v, found %q, back %q; want %q, %q", err, u.View().Found, u.View().Back, found, back)
		}
	}
	// GitHub lists by date, not by number. Drafts and half-made releases do not
	// count, nor do other tags.
	g.releases = []hubRelease{{v: "99.9.9", draft: true}, {v: "99.5.0", pre: true, bare: true}, {v: "nightly", pre: true}, {v: "99.0.1"}, {v: "99.0.10", pre: true}, {v: "99.0.2", pre: true}}
	check("99.0.1", "")
	for _, a := range g.asked {
		if !strings.HasPrefix(a, "https://github.com/me/mine/releases/latest/download/") {
			t.Error("a stable station asked for ", a)
		}
	}
	u.SetTesting(true)
	if u.View().Found != "" {
		t.Error("still offers what the other choice found")
	}
	check("99.0.10", "")
	if err := u.InstallFound(); err != nil {
		t.Fatal(err)
	}
	<-done
	b := readSlots(u.data).Trial
	if b == nil || b.Version != "99.0.10" {
		t.Fatal(b)
	}
	if got, _ := os.ReadFile(b.path(u.data)); string(got) != "program 99.0.10" {
		t.Errorf("installed %q", got)
	}
	// The same release, made stable: everyone gets it, from the same files.
	u.SetTesting(false)
	g.releases = []hubRelease{{v: "99.0.10"}, {v: "99.0.1"}}
	check("99.0.10", "")
	// Testing stations take a stable version when that is the newest.
	u.SetTesting(true)
	check("99.0.10", "")
	// Nothing at all, and another site, which has no testing versions.
	g.releases = nil
	if err := u.Check(); err == nil || !strings.Contains(err.Error(), "no file named release.json") {
		t.Error(err)
	}
	u.SetURL("https://x.invalid/r")
	if u.View().Tests {
		t.Error("offers testing versions from a site that has none")
	}
	g.asked = nil
	u.Check()
	if len(g.asked) != 1 || !strings.HasPrefix(g.asked[0], "https://x.invalid/r/release.json") {
		t.Error(g.asked)
	}
}

// Back from a testing version to an older stable one.
func TestGoBack(t *testing.T) {
	was := version
	defer func() { version = was }()
	version = "0.5.2"
	for _, c := range []struct {
		launcher, stable string
		trial            bool
		refused          string
	}{
		{"0.5.0", "0.5.1", true, ""},
		{"0.5.1", "0.5.1", false, ""}, // the launcher runs itself
		{"0.5.2", "0.5.1", false, "installed here by hand"},
		{"", "0.5.1", true, ""},   // an old launcher is older than that
		{"", "0.3.23", false, ""}, // and here may be the same
	} {
		t.Setenv(launcherEnv, c.launcher)
		u, g, done := newHub(t)
		testing := Build{Slot: "a", Version: version, SHA256: "aa"}
		s := Slots{Active: testing}
		s.save(u.data)
		g.releases = []hubRelease{{v: "0.5.2", pre: true}, {v: c.stable}}
		u.SetTesting(true)
		if err := u.Check(); err != nil || u.View().Back != "" || u.View().Found != "" {
			t.Error("a testing station is asked to go back: ", err)
		}
		if u.GoBack() == nil {
			t.Error("went back while set to testing")
		}
		u.SetTesting(false)
		if err := u.Check(); err != nil || u.View().Back != c.stable || u.View().Found != "" || u.View().ByHand != (c.refused != "") {
			t.Fatal(c, err, u.View())
		}
		if err := u.InstallFound(); err == nil {
			t.Error("went back without being asked")
		}
		err := u.GoBack()
		s = readSlots(u.data)
		if c.refused != "" {
			if err == nil || !strings.Contains(err.Error(), c.refused) || s.Trial != nil || s.Active != testing {
				t.Error(c, err, s)
			}
			continue
		}
		if err != nil {
			t.Fatal(c, err)
		}
		<-done
		if c.trial && (s.Trial == nil || s.Trial.Version != c.stable || s.Active != testing) {
			t.Error(c, s)
		}
		if !c.trial && (s.Trial != nil || s.Active.Version != c.stable || s.Previous != Build{}) {
			t.Error(c, s)
		}
	}
}
