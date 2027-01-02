// Meshmail is a mailbox and mesh router for amateur radio in one program.
// It practices on a simulated radio channel, and can run a real modem with the
// owner's transmit switch off until they turn it on.
package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"meshmail/core"
	"meshmail/release"
)

var version = "0.3.30" // a test build may set another

//go:embed web
var web embed.FS

func main() {
	dir, _ := os.UserConfigDir()
	env := func(k, d string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return d
	}
	data := flag.String("data", env("MESHMAIL_DATA", filepath.Join(dir, "meshmail")), "folder for messages, keys and settings")
	listen := flag.String("listen", env("MESHMAIL_LISTEN", "127.0.0.1:8073"), "address of the screens")
	quiet := flag.Bool("no-browser", false, "do not open a web browser")
	ver := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *ver {
		fmt.Println("SkyHop73", version)
		return
	}
	if os.Getenv(childEnv) == "" {
		if _, port, err := net.SplitHostPort(*listen); err == nil && running(port, *quiet) {
			return
		}
		code := launch(*data, os.Args[1:])
		if code != 0 && runtime.GOOS == "windows" && !*quiet {
			fmt.Println("Press Enter to close.")
			fmt.Scanln()
		}
		os.Exit(code)
	}
	password := os.Getenv("MESHMAIL_PASSWORD")
	if err := run(*data, *listen, password, *quiet); err != nil {
		fmt.Fprintln(os.Stderr, "SkyHop73 could not start:", err)
		os.Exit(1)
	}
}

// running shows the copy that is already running, if there is one.
func running(port string, quiet bool) bool {
	url := "http://" + net.JoinHostPort("127.0.0.1", port) + "/"
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(url + "api/ping")
	if err != nil {
		return false
	}
	r.Body.Close()
	if r.Header.Get("X-Meshmail") == "" {
		return false
	}
	fmt.Println("SkyHop73 is already running at", url)
	if !quiet {
		open(url)
	}
	return true
}

func run(data, listen, password string, quiet bool) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	local := host == "localhost" || ip != nil && ip.IsLoopback()
	if !local && len(password) < 8 {
		return errors.New("to open the screens to other computers, set MESHMAIL_PASSWORD to at least 8 characters")
	}
	url := "http://" + net.JoinHostPort("127.0.0.1", port) + "/"
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	app, err := OpenApp(data)
	if err != nil {
		return err
	}
	fmt.Println("SkyHop73", version, "is running at", url)
	fmt.Println("Messages are kept in", data)
	fmt.Println("Leave this window open. Closing it stops SkyHop73.")
	if !quiet {
		open(url)
	}
	child(app.Close)
	app.up = NewUpdater(data, app.Restart)
	app.up.SetURL(app.set.UpdateURL) // a bad one leaves the built-in address
	app.up.SetTesting(app.set.Testing)
	go app.up.Watch(func() bool { app.mu.Lock(); defer app.mu.Unlock(); return app.set.AutoUpdate })
	go func() {
		// Say we are well only once the screens answer and the station runs.
		if err := app.SelfCheck(url, password); err != nil {
			log.Print("self-check: ", err)
			return
		}
		os.WriteFile(os.Getenv(childEnv), []byte(version), 0o600)
	}()
	srv := &http.Server{Handler: guard(app.routes(), password), ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

func open(url string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	if c.Start() != nil {
		fmt.Println("Open", url, "in a web browser.")
		return
	}
	go c.Wait()
}

// guard keeps other web pages, and other computers without the password, out.
func guard(next http.Handler, password string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Meshmail", version)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
		if password != "" {
			_, p, _ := r.BasicAuth()
			if subtle.ConstantTimeCompare([]byte(p), []byte(password)) != 1 {
				h.Set("WWW-Authenticate", `Basic realm="SkyHop73"`)
				http.Error(w, "Password needed", http.StatusUnauthorized)
				return
			}
		} else {
			name := r.Host
			if n, _, err := net.SplitHostPort(r.Host); err == nil {
				name = n
			}
			if name != "localhost" && name != "127.0.0.1" && strings.Trim(name, "[]") != "::1" {
				http.Error(w, "Open this page at 127.0.0.1", http.StatusForbidden)
				return
			}
		}
		// A page from elsewhere cannot add this header without permission.
		if r.Method == http.MethodPost && r.Header.Get("X-Meshmail") == "" {
			http.Error(w, "Not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) routes() http.Handler {
	m := http.NewServeMux()
	page := func(path, file, kind string) {
		b, err := web.ReadFile("web/" + file)
		if err != nil {
			log.Fatal(err)
		}
		m.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", kind)
			w.Write(b)
		})
	}
	page("/{$}", "index.html", "text/html; charset=utf-8")
	page("/app.js", "app.js", "text/javascript; charset=utf-8")
	page("/dashboard.js", "dashboard.js", "text/javascript; charset=utf-8")
	page("/chat.js", "chat.js", "text/javascript; charset=utf-8")
	page("/guide.js", "guide.js", "text/javascript; charset=utf-8")
	page("/style.css", "style.css", "text/css; charset=utf-8")
	page("/logo.svg", "logo.svg", "image/svg+xml")
	icon, err := web.ReadFile("web/favicon.svg")
	if err != nil {
		log.Fatal(err)
	}
	m.HandleFunc("GET /favicon.svg", serveIcon(icon))
	page("/apple-touch-icon.png", "apple-touch-icon.png", "image/png")
	m.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {})
	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		reply(w, a.State(r.URL.Query().Get("view")), nil)
	})
	m.HandleFunc("GET /api/oldmail", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.OldMail(r.URL.Query().Get("call"))
		reply(w, v, err)
	})
	m.HandleFunc("GET /api/radio/devices", func(w http.ResponseWriter, r *http.Request) {
		d, err := a.Devices()
		reply(w, d, err)
	})
	m.HandleFunc("GET /api/gps", func(w http.ResponseWriter, r *http.Request) { reply(w, a.GPSChoices(), nil) })
	postUpTo := func(most int64, path string, f func([]byte) (any, error)) {
		m.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
			if err != nil {
				reply(w, nil, errors.New("That is too large."))
				return
			}
			v, err := f(b)
			reply(w, v, err)
		})
	}
	post := func(path string, f func([]byte) (any, error)) { postUpTo(64<<10, path, f) }
	a.mapRoutes(m, post)
	post("/api/settings", func(b []byte) (any, error) { return nil, a.Change(b) })
	m.HandleFunc("GET /api/trace", func(w http.ResponseWriter, r *http.Request) { reply(w, a.Trace(), nil) })
	post("/api/aprs/passcode", func(b []byte) (any, error) {
		var q struct{ Passcode string }
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("The passcode could not be read.")
		}
		return nil, a.SetPasscode(q.Passcode)
	})
	post("/api/key/accept", func(b []byte) (any, error) {
		var q struct{ Call string }
		json.Unmarshal(b, &q)
		return nil, a.AcceptKey(q.Call)
	})
	// The last 40 seconds of receive audio, for finding out why frames fail.
	m.HandleFunc("GET /api/radio/recording.wav", func(w http.ResponseWriter, r *http.Request) {
		i, _ := strconv.Atoi(r.URL.Query().Get("radio"))
		path, err := a.Record(i)
		if err != nil {
			reply(w, nil, err)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="meshmail-receive-audio.wav"`)
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, path)
	})
	post("/api/radio/tune", func(b []byte) (any, error) {
		var q struct {
			With  string
			Radio int
		}
		json.Unmarshal(b, &q)
		return nil, a.LevelTest(q.Radio, q.With)
	})
	// Room for the longest message even if JSON writes every character as six.
	postUpTo(6*core.MaxBody+4096, "/api/send", func(b []byte) (any, error) {
		var q struct {
			To, Subject, Body, Via string
			APRS                   bool
		}
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("The message could not be read.")
		}
		if q.APRS {
			id, err := a.SendAPRS(q.To, q.Via, q.Body)
			return map[string]string{"id": id}, err
		}
		id, err := a.Send(q.To, q.Subject, q.Body)
		return map[string]string{"id": id}, err
	})
	post("/api/mail", func(b []byte) (any, error) {
		var q struct {
			Action, ID string
			IDs        []string
		}
		if json.Unmarshal(b, &q) != nil || len(q.IDs) > 2000 {
			return nil, errors.New("That could not be read.")
		}
		// Several at once, from "Choose several" on the Mailbox page.
		for _, id := range q.IDs {
			if err := a.Mail(q.Action, id); err != nil {
				return nil, err
			}
		}
		if q.ID == "" && len(q.IDs) > 0 {
			return nil, nil
		}
		return nil, a.Mail(q.Action, q.ID)
	})
	post("/api/group", func(b []byte) (any, error) {
		var q struct {
			Was, Name string
			Calls     []string
		}
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("That could not be read.")
		}
		return nil, a.SaveGroup(q.Was, q.Name, q.Calls)
	})
	post("/api/chat", func(b []byte) (any, error) {
		var q struct{ Action, Text string }
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("That could not be read.")
		}
		return nil, a.Chat(q.Action, q.Text)
	})
	post("/api/board", func(b []byte) (any, error) {
		var q boardAction
		if json.Unmarshal(b, &q) != nil {
			return nil, errors.New("That could not be read.")
		}
		return nil, a.Board(q)
	})
	post("/api/update", func(b []byte) (any, error) {
		var q struct{ Action, URL string }
		json.Unmarshal(b, &q)
		switch q.Action {
		case "check":
			return nil, a.up.Check()
		case "install":
			return nil, a.up.InstallFound()
		case "back":
			return nil, a.up.GoBack()
		case "stable", "testing":
			return nil, a.SetTesting(q.Action == "testing")
		case "address":
			return nil, a.SetUpdateURL(q.URL)
		}
		return nil, errors.New("Unknown action.")
	})
	m.HandleFunc("POST /api/update/file", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.updateFile(http.MaxBytesReader(w, r.Body, 4*release.MaxFile)))
	})
	return m
}

func (a *App) updateFile(r io.Reader) error {
	if !a.up.View().Ready {
		return errors.New("Updates are not set up in this version.")
	}
	f, err := os.CreateTemp("", "meshmail-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, r)
	if err != nil {
		return errors.New("The file did not arrive whole.")
	}
	return a.up.InstallFile(f, n)
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	json.NewEncoder(w).Encode(v)
}
