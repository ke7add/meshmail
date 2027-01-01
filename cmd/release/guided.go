package main

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"meshmail/release"
)

const (
	keyFile = "PRIVATE-release-key.txt"
	pubFile = "public-key-to-send.txt"
	folder  = "upload"
)

// project is the GitHub address where releases go, set by build.sh.
var project string

// guided is what a double-click gets: it works in the program's own folder.
func guided(in io.Reader, out io.Writer) {
	r := bufio.NewReader(in)
	ask := func(q string) string {
		fmt.Fprint(out, q)
		s, _ := r.ReadString('\n')
		return strings.Trim(strings.TrimSpace(s), `"`)
	}
	dir := "."
	if p, err := os.Executable(); err == nil {
		dir = filepath.Dir(p)
	}
	var err error
	if _, e := os.Stat(filepath.Join(dir, folder, release.ListName)); e == nil {
		err = guidedSign(dir, ask, out)
	} else {
		err = guidedKey(dir, ask, out)
	}
	if err != nil {
		fmt.Fprintln(out, "\nIt did not work:", err)
	}
	ask("\nPress Enter to close this window.")
}

func guidedKey(dir string, ask func(string) string, out io.Writer) error {
	path := filepath.Join(dir, keyFile)
	if key, err := readKey(path); err == nil {
		pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
		fmt.Fprintf(out, "You already have a key here, so no new one was made.\n\nPublic key, safe to send:\n\n  %s\n", pub)
		return nil
	}
	fmt.Fprintln(out, "This makes the key that signs new versions of SkyHop73.")
	fmt.Fprintln(out, "Whoever has the private half can release updates, so keep it to yourself.")
	if !yes(ask("\nMake a key now? Type yes: ")) {
		return errors.New("nothing was made")
	}
	pub, err := keygen(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, pubFile), []byte(pub+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nDone. Two files are now in %s\n\n", dir)
	fmt.Fprintf(out, "  %s\n    Keep this secret. Copy it to two USB sticks. Never send or upload it.\n", keyFile)
	fmt.Fprintf(out, "  %s\n    Send this one. It is safe for anyone to see:\n\n  %s\n", pubFile, pub)
	return nil
}

func yes(s string) bool { return strings.EqualFold(s, "yes") || strings.EqualFold(s, "y") }

// newRelease is the page for a new release, marked as a pre-release.
func newRelease(v string) string {
	if !strings.HasPrefix(project, "https://github.com/") {
		return "your project on GitHub, then Releases, then \"Draft a new release\", tag v" + v
	}
	return strings.TrimSuffix(project, "/") + "/releases/new?tag=v" + v + "&title=SkyHop73+" + v + "&prerelease=1"
}

func guidedSign(dir string, ask func(string) string, out io.Writer) error {
	up := filepath.Join(dir, folder)
	e, err := load(up)
	if err != nil {
		return err
	}
	var l release.List
	if err := json.Unmarshal(e.Signed, &l); err != nil {
		return err
	}
	fmt.Fprintf(out, "Ready to sign SkyHop73 %s\n  What is new: %s\n  Good until:  %s\n", l.Version, l.Notes, l.Expires.Format("2 January 2006"))
	for _, f := range l.Files {
		p, err := os.Open(filepath.Join(up, f.Name))
		if err != nil {
			return fmt.Errorf("%s is missing from the %s folder", f.Name, folder)
		}
		err = f.Copy(io.Discard, p)
		p.Close()
		if err != nil {
			return fmt.Errorf("%s does not match the list, so nothing was signed", f.Name)
		}
	}
	fmt.Fprintln(out, "  Files:       all there and unchanged")
	path := filepath.Join(dir, keyFile)
	if _, err := os.Stat(path); err != nil {
		path = ask("\nDrag " + keyFile + " from your USB stick onto this window, then press Enter:\n")
	}
	key, err := readKey(path)
	if err != nil {
		return err
	}
	if !yes(ask("\nSign it, so that SkyHop73 copies will install it? Type yes: ")) {
		return errors.New("nothing was signed")
	}
	e.Sign(key)
	if err := save(up, e); err != nil {
		return err
	}
	whole := "meshmail-" + l.Version + "-signed.zip"
	if err := pack(up, filepath.Join(dir, whole)); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nSigned. Now put it on GitHub as a TESTING version.\n\n1. Open this page:\n\n  %s\n", newRelease(l.Version))
	fmt.Fprintf(out, "\n2. Add these files from the \"upload\" folder:\n\n  %s\n", release.ListName)
	for _, f := range l.Files {
		fmt.Fprintf(out, "  %s\n", f.Name)
	}
	fmt.Fprintln(out, "\n3. Check that \"Set as a pre-release\" is ticked, then publish. Only stations\n   set to Testing will get it.")
	fmt.Fprintln(out, "\nLater, to make it STABLE for everyone: edit that release on GitHub, untick\n\"Set as a pre-release\", tick \"Set as the latest release\", and save.\nNothing has to be signed or uploaded again.")
	fmt.Fprintf(out, "\nTo install without the internet, use this file from this folder:\n\n  %s\n", whole)
	return nil
}
