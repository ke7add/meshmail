package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestFromWebsite walks the whole path a release takes: the guided program
// makes a key and signs, the files go to an ordinary website folder, and a
// running copy finds and installs them.
func TestFromWebsite(t *testing.T) {
	if testing.Short() {
		t.Skip("builds several programs")
	}
	dir := t.TempDir()
	run := func(in, stdin, name string, a ...string) string {
		t.Helper()
		c := exec.Command(name, a...)
		c.Dir, c.Stdin = in, strings.NewReader(stdin)
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, a, err, b)
		}
		return string(b)
	}
	kit, usb := filepath.Join(dir, "kit"), filepath.Join(dir, "usb")
	up := filepath.Join(kit, "upload")
	os.MkdirAll(up, 0o700)
	os.MkdirAll(usb, 0o700)
	run(".", "", "go", "build", "-o", filepath.Join(usb, "sign"), "./cmd/release")
	run(".", "", "go", "build", "-o", filepath.Join(kit, "sign"), "./cmd/release")

	keyPath := filepath.Join(usb, "PRIVATE-release-key.txt")
	if out := run(usb, "no\n\n", "./sign"); !strings.Contains(out, "nothing was made") {
		t.Fatal(out)
	}
	run(usb, "yes\n\n", "./sign")
	private, _ := os.ReadFile(keyPath)
	pub, _ := os.ReadFile(filepath.Join(usb, "public-key-to-send.txt"))
	if out := run(usb, "yes\n\n", "./sign"); !strings.Contains(out, "already have a key") || strings.Contains(out, strings.TrimSpace(string(private))) {
		t.Fatal(out)
	}

	// The site behaves like many shared hosts: it turns away unnamed programs,
	// squeezes text, answers a missing file with a page, and refuses .exe.
	seen, wall := "", 0
	site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ua := r.UserAgent(); ua == "" || strings.HasPrefix(ua, "Go-http") || strings.HasSuffix(r.URL.Path, ".exe") {
			http.Error(w, "forbidden", 403)
			return
		}
		if wall != 0 {
			if wall == 1 {
				w.Header().Set("Cf-Mitigated", "challenge")
			}
			http.Error(w, "<html>Just a moment...</html>", 403)
			return
		}
		seen += r.URL.String() + "\n"
		// Like GitHub, send the "latest" address on to where the file is kept.
		if strings.HasPrefix(r.URL.Path, "/moved/latest/") {
			http.Redirect(w, r, "/kept/v1.1.0/"+filepath.Base(r.URL.Path)+"?sig=abc", 302)
			return
		}
		b, err := os.ReadFile(filepath.Join(dir, "site", filepath.Base(r.URL.Path)))
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			io.WriteString(w, "<html>Oops, nothing here</html>")
			return
		}
		if strings.HasSuffix(r.URL.Path, ".json") && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			z.Write(b)
			z.Close()
			return
		}
		w.Write(b)
	}))
	site.StartTLS()
	defer site.Close()
	os.Mkdir(filepath.Join(dir, "site"), 0o700)
	ca := filepath.Join(dir, "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: site.Certificate().Raw}), 0o600)

	src := filepath.Join(dir, "src")
	if err := os.CopyFS(src, os.DirFS(".")); err != nil {
		t.Fatal(err)
	}
	trust, _ := json.Marshal(map[string]any{"url": site.URL + "/meshmail/", "threshold": 1, "keys": []string{strings.TrimSpace(string(pub))}})
	os.WriteFile(filepath.Join(src, "release-keys.json"), trust, 0o600)
	file := "meshmail-1.1.0-" + runtime.GOOS + "-" + runtime.GOARCH + ".bin"
	run(src, "", "go", "build", "-ldflags", "-X main.version=1.0.0", "-o", filepath.Join(dir, "m"), ".")
	run(src, "", "go", "build", "-ldflags", "-X main.version=1.1.0", "-o", filepath.Join(up, file), ".")
	run(kit, "", "./sign", "list", "1.1.0", "365", "Faster first message.", "upload")

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	c := exec.Command(filepath.Join(dir, "m"), "-data", filepath.Join(dir, "data"), "-listen", addr, "-no-browser")
	c.Env = append(os.Environ(), "SSL_CERT_FILE="+ca, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Signal(syscall.SIGTERM); c.Wait() }()
	state := func() *State {
		s := &State{}
		if r, err := http.Get("http://" + addr + "/api/state"); err == nil {
			json.NewDecoder(r.Body).Decode(s)
			r.Body.Close()
		}
		return s
	}
	post := func(body string) string {
		q, _ := http.NewRequest("POST", "http://"+addr+"/api/update", bytes.NewReader([]byte(body)))
		q.Header.Set("X-Meshmail", "1")
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	wait(t, "start", 20*time.Second, func() bool { return state().Version == "1.0.0" })
	check := func(want string) {
		t.Helper()
		post(`{"action":"check"}`)
		wait(t, want, 10*time.Second, func() bool {
			u := state().Update
			return u.Busy == "" && (strings.Contains(u.Error, want) || u.Found != "" && u.Found == want)
		})
	}
	put := func(names ...string) {
		for _, n := range names {
			b, _ := os.ReadFile(filepath.Join(up, n))
			os.WriteFile(filepath.Join(dir, "site", n), b, 0o600)
		}
	}
	wall = 1
	check("proof of a person at a browser")
	wall = 2
	check("refused the download (error 403)")
	wall = 0
	check("no file named release.json")
	if r := post(`{"action":"address","url":"http://plain.example/"}`); !strings.Contains(r, "not an https") {
		t.Fatal(r)
	}
	built := state().Update.URL
	post(`{"action":"address","url":"` + site.URL + `/moved/latest"}`)
	if u := state().Update; !u.Own || u.URL != site.URL+"/moved/latest/" || u.URL == built {
		t.Fatal("address not changed: ", u)
	}
	put("release.json")
	check("0 of the 1 needed") // forgot to sign

	good, _ := os.ReadFile(filepath.Join(up, file))
	os.WriteFile(filepath.Join(up, file), append(good, 'x'), 0o600)
	if out := run(kit, keyPath+"\nyes\n\n", "./sign"); !strings.Contains(out, "nothing was signed") {
		t.Fatal(out)
	}
	os.WriteFile(filepath.Join(up, file), good, 0o600)
	out := run(kit, `"`+keyPath+"\"\nyes\n\n", "./sign")
	if !strings.Contains(out, "Signed. On GitHub, make a new release named v1.1.0") || strings.Contains(out, strings.TrimSpace(string(private))) {
		t.Fatal(out)
	}
	t.Log("\n" + out)
	put("release.json")
	check("1.1.0")
	post(`{"action":"install"}`) // the program itself was not uploaded
	wait(t, "missing program noticed", 10*time.Second, func() bool { return strings.Contains(state().Update.Error, "no file named "+file) })
	put(file)
	post(`{"action":"install"}`)
	wait(t, "version 1.1.0", 40*time.Second, func() bool { return state().Version == "1.1.0" })
	wait(t, "kept", 30*time.Second, func() bool { return strings.Contains(state().Update.Note, "Updated to version 1.1.0") })
	if u := state().Update; !u.Own || u.URL != site.URL+"/moved/latest/" {
		t.Error("the address did not survive the restart: ", u.URL)
	}
	post(`{"action":"address","url":""}`)
	if u := state().Update; u.Own || u.URL != built {
		t.Error("built-in address not restored: ", u.URL)
	}
	if !strings.Contains(seen, "/kept/v1.1.0/"+file) {
		t.Error("the redirect was not followed: ", seen)
	}
	if !strings.Contains(seen, "release.json?t=") {
		t.Error("a stale list could be served: ", seen)
	}
}
