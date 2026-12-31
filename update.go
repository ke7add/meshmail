package main

import (
	"archive/zip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"meshmail/release"
)

//go:embed release-keys.json
var releaseKeys []byte

type Updater struct {
	data    string
	trust   release.Trust
	system  string
	client  *http.Client
	restart func()

	busy sync.Mutex // one check or install at a time
	mu   sync.Mutex
	view UpdateView
	list *release.List
	url  string // where updates come from: the built-in address, or the owner's
}

type UpdateView struct {
	Ready  bool   `json:"ready"`  // release keys are built in
	Online bool   `json:"online"` // there is an address to check
	Busy   string `json:"busy"`
	Found  string `json:"found"` // a newer version to offer
	Notes  string `json:"notes"`
	Note   string `json:"note"`
	Error  string `json:"error"`
	Check  int64  `json:"checked"`
	URL    string `json:"url"`
	Own    bool   `json:"own"` // the owner chose the address
}

func NewUpdater(data string, restart func()) *Updater {
	t, err := release.ParseTrust(releaseKeys)
	u := &Updater{data: data, trust: t, system: runtime.GOOS + "-" + runtime.GOARCH, restart: restart,
		client: &http.Client{Timeout: 10 * time.Minute, CheckRedirect: httpsOnly}}
	u.view.Ready = t.Ready()
	u.SetURL("")
	if err != nil {
		u.view.Error = "Updates are off: " + err.Error()
	}
	return u
}

func (u *Updater) View() UpdateView {
	u.mu.Lock()
	defer u.mu.Unlock()
	v := u.view
	v.Note = readSlots(u.data).Note
	return v
}

// updateURL tidies an address typed by a person. A GitHub project page becomes
// the place where GitHub keeps the files of the newest release.
func updateURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	p, err := url.Parse(s)
	if err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil || p.RawQuery != "" || p.Fragment != "" {
		return "", errors.New("That is not an https:// web address.")
	}
	path := strings.Split(strings.Trim(p.Path, "/"), "/")
	if host := strings.ToLower(p.Host); host == "github.com" || host == "www.github.com" {
		if len(path) < 2 || path[0] == "" {
			return "", errors.New("Give the whole GitHub project address, such as https://github.com/name/project.")
		}
		return "https://github.com/" + path[0] + "/" + strings.TrimSuffix(path[1], ".git") + "/releases/latest/download/", nil
	}
	p.Path = strings.TrimSuffix(p.Path, "/") + "/"
	return p.String(), nil
}

// SetURL uses the owner's address, or the built-in one if that is empty.
func (u *Updater) SetURL(s string) error {
	own, err := updateURL(s)
	if err != nil {
		return err
	}
	built, err := updateURL(u.trust.URL)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.url = built
	if own != "" {
		u.url = own
	}
	v := &u.view
	v.URL, v.Own, v.Online = u.url, u.url != built, v.Ready && u.url != ""
	u.list, v.Found, v.Notes, v.Error, v.Check = nil, "", "", "", 0
	return nil
}

func (u *Updater) address() string { u.mu.Lock(); defer u.mu.Unlock(); return u.url }

func (u *Updater) change(f func(*UpdateView)) { u.mu.Lock(); f(&u.view); u.mu.Unlock() }

// begin claims the updater, and end shows how it went.
func (u *Updater) begin(what string) (func(error) error, error) {
	if !u.busy.TryLock() {
		return nil, errors.New("An update is already in progress.")
	}
	u.change(func(v *UpdateView) { v.Busy, v.Error = what, "" })
	return func(err error) error {
		u.change(func(v *UpdateView) {
			v.Busy = ""
			if err != nil {
				v.Error = err.Error()
			}
		})
		u.busy.Unlock()
		return err
	}, nil
}

func httpsOnly(r *http.Request, via []*http.Request) error {
	if r.URL.Scheme != "https" || len(via) > 5 {
		return errors.New("bad redirect")
	}
	return nil
}

type noFile string

func (n noFile) Error() string { return "The release site has no file named " + string(n) + "." }

// get reads a plain file from an ordinary website folder. It says who is
// asking, because many sites turn away programs that do not, and it asks for a
// fresh copy, because many sites keep old ones.
func (u *Updater) get(name string, limit int64) (io.ReadCloser, error) {
	q, err := http.NewRequest("GET", u.address()+name, nil)
	if err != nil {
		return nil, errors.New("The release address is wrong.")
	}
	q.Header.Set("User-Agent", "Meshmail/"+version)
	q.Header.Set("Cache-Control", "no-cache")
	if name == release.ListName && q.URL.Host != "github.com" {
		q.URL.RawQuery = fmt.Sprint("t=", time.Now().Unix())
	}
	r, err := u.client.Do(q)
	if err != nil {
		return nil, errors.New("The release site could not be reached. Check the internet connection.")
	}
	if r.Header.Get("Cf-Mitigated") != "" {
		r.Body.Close()
		return nil, errors.New("The release site wants proof of a person at a browser, which SkyHop73 cannot give. The site's owner has to allow these downloads, or keep them somewhere else. You can still install from a file.")
	}
	if r.StatusCode == 401 || r.StatusCode == 403 || r.StatusCode == 429 {
		r.Body.Close()
		return nil, fmt.Errorf("The release site refused the download (error %d). Try again later. If it keeps happening, the site's owner has to allow these downloads. You can still install from a file.", r.StatusCode)
	}
	if r.StatusCode == 404 || r.StatusCode == 200 && strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		r.Body.Close()
		return nil, noFile(name)
	}
	if r.StatusCode != 200 {
		r.Body.Close()
		return nil, fmt.Errorf("The release site answered with error %d.", r.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(r.Body, limit), r.Body}, nil
}

// Check reads the signed list from the release site.
func (u *Updater) Check() error {
	if !u.trust.Ready() || u.address() == "" {
		return errors.New("Internet updates are not set up in this version.")
	}
	end, err := u.begin("Checking")
	if err != nil {
		return err
	}
	_, err = u.look()
	return end(err)
}

// look reads the signed list, and offers what it holds if that is newer.
func (u *Updater) look() (*release.List, error) {
	r, err := u.get(release.ListName, release.MaxList+1)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, errors.New("The release list did not arrive whole.")
	}
	l, err := u.trust.Verify(b, time.Now())
	if err != nil {
		return nil, err
	}
	newer := release.Newer(l.Version, version)
	if _, err := u.file(l); newer && err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.view.Check = time.Now().Unix()
	u.list, u.view.Found, u.view.Notes = nil, "", ""
	if newer {
		u.list, u.view.Found, u.view.Notes = l, l.Version, l.Notes
	}
	return l, nil
}

// file picks this computer's file, and refuses old or failed versions.
func (u *Updater) file(l *release.List) (release.File, error) {
	if !release.Newer(l.Version, version) {
		return release.File{}, fmt.Errorf("That is version %s, and version %s is already running.", l.Version, version)
	}
	f, ok := l.Files[u.system]
	if !ok {
		return f, errors.New("That update has nothing for this kind of computer (" + u.system + ").")
	}
	if slices.Contains(readSlots(u.data).Bad, f.SHA256) {
		return f, fmt.Errorf("Version %s was tried here and failed, so it will not be installed again.", l.Version)
	}
	return f, nil
}

// InstallFound downloads and installs the newest version. It reads the list
// again first: the site keeps only the newest release at its address, so the
// file that an earlier check found is gone once a newer release is out.
func (u *Updater) InstallFound() error {
	end, err := u.begin("Downloading")
	if err != nil {
		return err
	}
	return end(func() error {
		u.mu.Lock()
		found := u.list != nil
		u.mu.Unlock()
		if !found {
			return errors.New("Check for updates first.")
		}
		for last := false; ; last = true {
			l, err := u.look()
			if err != nil {
				return err
			}
			f, err := u.file(l)
			if err != nil {
				return err
			}
			r, err := u.get(f.Name, f.Size+1)
			if errors.As(err, new(noFile)) {
				if !last {
					continue // a release may have come out since the list was read
				}
				return fmt.Errorf("%w The release may still be going up. Try again in a few minutes, or install from a file.", err)
			}
			if err != nil {
				return err
			}
			defer r.Close()
			return u.install(l, f, r)
		}
	}())
}

// InstallFile installs an update carried on a USB stick or local network.
func (u *Updater) InstallFile(r io.ReaderAt, size int64) error {
	end, err := u.begin("Checking the file")
	if err != nil {
		return err
	}
	return end(func() error {
		z, err := zip.NewReader(r, size)
		if err != nil {
			return errors.New("This is not a SkyHop73 update.")
		}
		m, err := release.FromZip(z, release.ListName)
		if err != nil {
			return errors.New("This is not a SkyHop73 update.")
		}
		b, err := io.ReadAll(io.LimitReader(m, release.MaxList+1))
		m.Close()
		if err != nil {
			return errors.New("The update file is damaged or has been changed.")
		}
		l, err := u.trust.Verify(b, time.Now())
		if err != nil {
			return err
		}
		f, err := u.file(l)
		if err != nil {
			return err
		}
		p, err := release.FromZip(z, f.Name)
		if err != nil {
			return err
		}
		defer p.Close()
		return u.install(l, f, p)
	}())
}

// install fills the spare slot. The running version is never touched.
func (u *Updater) install(l *release.List, f release.File, r io.Reader) error {
	if os.Getenv(childEnv) == "" {
		return errors.New("This copy was started without its launcher, so it cannot update itself.")
	}
	s := readSlots(u.data)
	b := Build{Slot: "a", Version: l.Version, SHA256: f.SHA256}
	if s.Active.Slot == "a" {
		b.Slot = "b"
	}
	if s.Previous.Slot == b.Slot {
		s.Previous = Build{}
		if err := s.save(u.data); err != nil {
			return fmt.Errorf("The update could not be saved: %w", err)
		}
	}
	path := b.path(u.data)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("The update could not be saved: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "new-*")
	if err != nil {
		return fmt.Errorf("The update could not be saved: %w", err)
	}
	defer os.Remove(tmp.Name())
	err = f.Copy(tmp, r)
	if err == nil {
		err = tmp.Chmod(0o700)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return err
	}
	s.Trial, s.Tries = &b, 0
	s.Note = "Trying version " + b.Version + "."
	if err := s.save(u.data); err != nil {
		return fmt.Errorf("The update could not be saved: %w", err)
	}
	u.change(func(v *UpdateView) { v.Found = "" })
	go u.restart()
	return nil
}

// Watch checks once a day, and installs by itself only if the owner said so.
func (u *Updater) Watch(auto func() bool) {
	for wait := 2 * time.Minute; ; wait = 24 * time.Hour {
		time.Sleep(wait)
		if !u.View().Online {
			continue
		}
		if err := u.Check(); err != nil {
			log.Print("update check: ", err)
			continue
		}
		if u.View().Found != "" && auto() {
			if err := u.InstallFound(); err != nil {
				log.Print("update: ", err)
			}
		}
	}
}
