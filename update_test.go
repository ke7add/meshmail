package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"meshmail/release"
)

// TestUpdates drives real programs: a launcher, good versions and bad ones,
// all signed with keys that exist only inside this test.
func TestUpdates(t *testing.T) {
	if testing.Short() {
		t.Skip("builds several programs")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	sh := func(in string, name string, a ...string) string {
		t.Helper()
		c := exec.Command(name, a...)
		c.Dir = in
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, a, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	tool := filepath.Join(dir, "release")
	sh(".", "go", "build", "-o", tool, "./cmd/release")
	var pubs []string
	for i := 0; i < 3; i++ {
		pubs = append(pubs, sh(dir, tool, "keygen", fmt.Sprint("key", i)))
	}
	other := sh(dir, tool, "keygen", "stranger")
	_ = other
	if err := os.CopyFS(src, os.DirFS(".")); err != nil {
		t.Fatal(err)
	}
	trust := fmt.Sprintf(`{"url":"https://updates.invalid","threshold":2,"keys":["%s","%s","%s"]}`, pubs[0], pubs[1], pubs[2])
	os.WriteFile(filepath.Join(src, "release-keys.json"), []byte(trust), 0o600)
	build := func(v string) []byte {
		out := filepath.Join(dir, "m-"+v)
		sh(src, "go", "build", "-ldflags", "-X main.version="+v, "-o", out, ".")
		b, _ := os.ReadFile(out)
		return b
	}
	bad := func(code string) []byte {
		f := filepath.Join(dir, "bad.go")
		os.WriteFile(f, []byte("package main\nimport (\"os\";\"time\")\nvar _ = os.Exit\nvar _ = time.Sleep\nfunc main(){"+code+"}"), 0o600)
		sh(dir, "go", "build", "-o", "bad", f)
		b, _ := os.ReadFile(filepath.Join(dir, "bad"))
		return b
	}
	n := 0
	pack := func(v string, prog []byte, days int, keys ...string) []byte {
		n++
		d := filepath.Join(dir, fmt.Sprint("rel", n))
		os.Mkdir(d, 0o700)
		os.WriteFile(filepath.Join(d, "meshmail-"+runtime.GOOS+"-"+runtime.GOARCH), prog, 0o600)
		sh(dir, tool, "list", v, fmt.Sprint(days), "test", d)
		for _, k := range keys {
			sh(dir, tool, "sign", k, d)
		}
		sh(dir, tool, "pack", d, d+".zip")
		b, _ := os.ReadFile(d + ".zip")
		return b
	}
	v1, v2, v3 := build("1.0.0"), build("1.1.0"), build("1.2.0")
	_ = v1

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	data := filepath.Join(dir, "data")
	start := func() (*exec.Cmd, func()) {
		c := exec.Command(filepath.Join(dir, "m-1.0.0"), "-data", data, "-listen", addr, "-no-browser")
		c.Stdout, c.Stderr = io.Discard, io.Discard
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c, func() { c.Process.Signal(syscall.SIGTERM); c.Wait() }
	}
	post := func(path string, body []byte) string {
		q, _ := http.NewRequest("POST", "http://"+addr+path, bytes.NewReader(body))
		q.Header.Set("X-Meshmail", "1")
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	state := func() *State {
		r, err := http.Get("http://" + addr + "/api/state")
		if err != nil {
			return &State{}
		}
		defer r.Body.Close()
		s := &State{}
		json.NewDecoder(r.Body).Decode(s)
		return s
	}
	runs := func(v string) {
		t.Helper()
		wait(t, "version "+v+" running", 30*time.Second, func() bool { return state().Version == v })
	}
	_, stop := start()
	defer func() { stop() }()
	runs("1.0.0")
	if r := post("/api/settings", []byte(`{"call":"W7AAA","txOff":true}`)); !strings.Contains(r, "ok") {
		t.Fatal(r)
	}
	post("/api/send", []byte(`{"to":"QK7PAL","subject":"keep me","body":"through every update"}`))

	refuse := func(what string, z []byte, want string) {
		t.Helper()
		if r := post("/api/update/file", z); !strings.Contains(r, want) {
			t.Errorf("%s: got %s", what, r)
		}
	}
	refuse("one signature", pack("1.1.0", v2, 9, "key0"), "1 of the 2")
	refuse("same key twice", pack("1.1.0", v2, 9, "key0", "key0"), "1 of the 2")
	refuse("a stranger's key", pack("1.1.0", v2, 9, "key0", "stranger"), "1 of the 2")
	refuse("expired", pack("1.1.0", v2, -1, "key0", "key1"), "expired")
	refuse("older", pack("0.9.0", v2, 9, "key0", "key1"), "already running")
	refuse("not an update", []byte("hello"), "not a SkyHop73 update")
	good := pack("1.1.0", v2, 9, "key0", "key2")
	refuse("changed program", swap(t, good, func(b []byte) []byte { b[len(b)/2] ^= 1; return b }), "damaged or has been changed")
	if state().Version != "1.0.0" {
		t.Fatal("a refused update changed something")
	}
	accept := func(z []byte) {
		t.Helper()
		if r := post("/api/update/file", z); !strings.Contains(r, "ok") {
			t.Fatal(r)
		}
	}
	fails := func(why string) {
		t.Helper()
		wait(t, "rollback: "+why, 75*time.Second, func() bool { return strings.Contains(state().Update.Note, why) })
	}
	accept(good)
	runs("1.1.0")
	wait(t, "marked good", 20*time.Second, func() bool { return strings.Contains(state().Update.Note, "Updated to version 1.1.0") })

	crash := pack("1.2.0", bad("os.Exit(1)"), 9, "key0", "key1")
	accept(crash)
	fails("did not pass its self-check, so version 1.1.0 is running")
	refuse("a version that failed", crash, "tried here and failed")

	accept(pack("1.2.0", bad(`os.WriteFile(os.Getenv("MESHMAIL_CHILD"),nil,0600);time.Sleep(time.Second);os.Exit(3)`), 9, "key0", "key1"))
	fails("kept stopping, so version 1.1.0 is running")

	accept(pack("1.2.0", v3, 9, "key1", "key2"))
	runs("1.2.0")
	wait(t, "marked good", 20*time.Second, func() bool { return strings.Contains(state().Update.Note, "Updated to version 1.2.0") })
	stop()
	// A damaged slot falls back to the version before.
	s := readSlots(data)
	os.WriteFile(s.Active.path(data), []byte("broken"), 0o700)
	_, stop = start()
	runs("1.1.0")
	m := state().Mail["sent"]
	if len(m) != 1 || m[0].Subject != "keep me" {
		t.Fatal("mail was lost")
	}
}

func swap(t *testing.T, z []byte, f func([]byte) []byte) []byte {
	r, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, x := range r.File {
		o, _ := x.Open()
		b, _ := io.ReadAll(o)
		if x.Name != release.ListName {
			b = f(b)
		}
		e, _ := w.Create(x.Name)
		e.Write(b)
	}
	w.Close()
	return out.Bytes()
}

// The internet route, against a pretend release site.
func TestOnlineCheck(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	files := map[string][]byte{}
	put := func(v string, days int) {
		b, _ := json.Marshal(release.List{App: "meshmail", Version: v, Expires: time.Now().AddDate(0, 0, days), Files: map[string]release.File{
			runtime.GOOS + "-" + runtime.GOARCH: {Name: "meshmail-x", Size: 1, SHA256: strings.Repeat("ab", 32)}}})
		e := release.Envelope{Signed: b}
		e.Sign(key)
		files["/r/release.json"], _ = json.Marshal(e)
	}
	u := NewUpdater(t.TempDir(), func() {})
	if v := u.View(); !v.Ready || !v.Online || v.Error != "" {
		t.Fatal("the built-in release key or address is wrong: ", v.Error)
	}
	u.trust = release.Trust{}
	if u.Check() == nil {
		t.Fatal("checked without a key")
	}
	u.trust, _ = release.ParseTrust([]byte(`{"url":"https://x.invalid/r","threshold":1,"keys":["` + base64.StdEncoding.EncodeToString(pub) + `"]}`))
	u.client = &http.Client{Transport: site(files)}
	u.SetURL("")
	if err := u.Check(); err == nil || !strings.Contains(err.Error(), "no file named release.json") {
		t.Error(err)
	}
	put(version, 5)
	if err := u.Check(); err != nil || u.View().Found != "" {
		t.Error("same version offered ", err)
	}
	put("99.0.0", 5)
	if err := u.Check(); err != nil || u.View().Found != "99.0.0" {
		t.Error(err)
	}
	put("99.0.1", -1)
	if u.Check() == nil {
		t.Error("took an expired list")
	}
	if _, err := release.ParseTrust([]byte(`{"url":"http://plain","threshold":1,"keys":["` + base64.StdEncoding.EncodeToString(pub) + `"]}`)); err == nil {
		t.Error("took a plain http address")
	}
}

// A newer release comes out between the check and the install. The site then
// has only the newer files.
func TestReleaseChangesAfterCheck(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	files := map[string][]byte{}
	list := func(v string) {
		b := []byte("program " + v)
		s, _ := json.Marshal(release.List{App: "meshmail", Version: v, Expires: time.Now().AddDate(0, 0, 5), Files: map[string]release.File{
			runtime.GOOS + "-" + runtime.GOARCH: {Name: "meshmail-" + v, Size: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}}})
		e := release.Envelope{Signed: s}
		e.Sign(key)
		clear(files)
		files["/r/release.json"], _ = json.Marshal(e)
	}
	program := func(v string) { files["/r/meshmail-"+v] = []byte("program " + v) }
	t.Setenv(childEnv, "1")
	start := func() (*Updater, chan bool) {
		done := make(chan bool, 1)
		u := NewUpdater(t.TempDir(), func() { done <- true })
		u.trust, _ = release.ParseTrust([]byte(`{"url":"https://x.invalid/r","threshold":1,"keys":["` + base64.StdEncoding.EncodeToString(pub) + `"]}`))
		u.client = &http.Client{Transport: site(files)}
		u.SetURL("")
		list("99.0.0")
		program("99.0.0")
		if err := u.Check(); err != nil || u.View().Found != "99.0.0" {
			t.Fatal(err)
		}
		return u, done
	}
	u, done := start()
	list("99.0.1")
	program("99.0.1")
	if err := u.InstallFound(); err != nil {
		t.Fatal(err)
	}
	<-done
	b := readSlots(u.data).Trial
	if b == nil || b.Version != "99.0.1" {
		t.Fatal("not the newer version: ", b)
	}
	if got, _ := os.ReadFile(b.path(u.data)); string(got) != "program 99.0.1" {
		t.Errorf("installed %q", got)
	}

	// The release changes just after the list is read again.
	u, done = start()
	reads := 0
	u.client = &http.Client{Transport: hook(func(r *http.Request) (*http.Response, error) {
		p, err := site(files).RoundTrip(r)
		if reads++; reads == 1 {
			list("99.0.2")
			program("99.0.2")
		}
		return p, err
	})}
	if err := u.InstallFound(); err != nil {
		t.Fatal(err)
	}
	<-done
	if b := readSlots(u.data).Trial; b == nil || b.Version != "99.0.2" {
		t.Fatal("not the newer version: ", b)
	}

	// The list is up but the program is not yet.
	u, _ = start()
	list("99.0.3")
	if err := u.InstallFound(); err == nil || !strings.Contains(err.Error(), "no file named meshmail-99.0.3. The release may still be going up") {
		t.Error(err)
	}
	// The newer release was taken back.
	list(version)
	if err := u.InstallFound(); err == nil || !strings.Contains(err.Error(), "already running") || u.View().Found != "" {
		t.Error(err, u.View().Found)
	}
}

type hook func(*http.Request) (*http.Response, error)

func (h hook) RoundTrip(r *http.Request) (*http.Response, error) { return h(r) }

type site map[string][]byte

func (s site) RoundTrip(r *http.Request) (*http.Response, error) {
	b, ok := s[r.URL.Path]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}, Request: r}, nil
}
