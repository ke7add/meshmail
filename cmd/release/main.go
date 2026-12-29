// Release makes and signs update files. It publishes nothing.
//
//	release keygen KEYFILE                 make a key; keep KEYFILE offline
//	release list VERSION DAYS NOTES DIR    write DIR/release.json for its files
//	release sign KEYFILE DIR               add one signature
//	release pack DIR OUT.zip               make the offline update file
//	release                                ask what to do, step by step
package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"meshmail/release"
)

func main() {
	if len(os.Args) == 1 {
		guided(os.Stdin, os.Stdout)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(a []string) error {
	switch {
	case len(a) == 2 && a[0] == "keygen":
		pub, err := keygen(a[1])
		if err == nil {
			fmt.Println(pub)
		}
		return err
	case len(a) == 5 && a[0] == "list":
		days, err := strconv.Atoi(a[2])
		if err != nil {
			return err
		}
		l := release.List{App: "meshmail", Version: a[1], Notes: a[3], Expires: time.Now().AddDate(0, 0, days).UTC(), Files: map[string]release.File{}}
		names, err := filepath.Glob(filepath.Join(a[4], "meshmail-*"))
		if err != nil {
			return err
		}
		for _, n := range names {
			b, err := os.ReadFile(n)
			if err != nil {
				return err
			}
			h := sha256.Sum256(b)
			base := filepath.Base(n)
			sys := strings.TrimPrefix(strings.TrimPrefix(base, "meshmail-"), a[1]+"-")
			sys = strings.TrimSuffix(strings.TrimSuffix(sys, ".bin"), ".exe")
			l.Files[sys] = release.File{Name: base, Size: int64(len(b)), SHA256: hex.EncodeToString(h[:])}
		}
		if len(l.Files) == 0 {
			return errors.New("no meshmail-SYSTEM files in " + a[4])
		}
		b, _ := json.Marshal(l)
		return save(a[4], &release.Envelope{Signed: b})
	case len(a) == 3 && a[0] == "sign":
		key, err := readKey(a[1])
		if err != nil {
			return err
		}
		e, err := load(a[2])
		if err != nil {
			return err
		}
		fmt.Printf("Signing: %s\n", e.Signed)
		e.Sign(key)
		return save(a[2], e)
	case len(a) == 3 && a[0] == "pack":
		return pack(a[1], a[2])
	}
	return errors.New("usage: release keygen KEYFILE | list VERSION DAYS NOTES DIR | sign KEYFILE DIR | pack DIR OUT.zip")
}

// keygen writes a new private key and returns the public one.
func keygen(path string) (string, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(f, base64.StdEncoding.EncodeToString(key.Seed()))
	if err := f.Sync(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pub), f.Close()
}

func readKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("that is not a key file")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// pack puts a release in one file, for WordPress or a USB stick.
func pack(dir, to string) error {
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	z := zip.NewWriter(out)
	names, _ := filepath.Glob(filepath.Join(dir, "meshmail-*"))
	for _, n := range append(names, filepath.Join(dir, release.ListName)) {
		b, err := os.ReadFile(n)
		if err != nil {
			return err
		}
		w, err := z.Create(filepath.Base(n))
		if err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return out.Close()
}

func load(dir string) (*release.Envelope, error) {
	b, err := os.ReadFile(filepath.Join(dir, release.ListName))
	if err != nil {
		return nil, err
	}
	e := &release.Envelope{}
	return e, json.Unmarshal(b, e)
}

func save(dir string, e *release.Envelope) error {
	b, _ := json.MarshalIndent(e, "", " ")
	return os.WriteFile(filepath.Join(dir, release.ListName), b, 0o644)
}
