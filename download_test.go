package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"meshmail/release"
)

// A connection that drops, stalls or misbehaves while an update comes down.
func TestDownload(t *testing.T) {
	a, b := stillFor, stallWait
	stillFor, stallWait = 300*time.Millisecond, time.Millisecond
	defer func() { stillFor, stallWait = a, b }()
	file := make([]byte, 300_000)
	rand.New(rand.NewSource(1)).Read(file)
	f := release.File{Name: "x.bin", Size: int64(len(file)), SHA256: fmt.Sprintf("%x", sha256.Sum256(file))}
	for _, c := range []struct {
		name, want string
		serve      func(w http.ResponseWriter, r *http.Request, try, at int)
	}{
		{"whole", "", func(w http.ResponseWriter, r *http.Request, try, at int) { w.Write(file) }},
		{"drops often", "", func(w http.ResponseWriter, r *http.Request, try, at int) {
			part(w, file, at)
			w.Write(file[at:min(at+20_000, len(file))])
		}},
		{"drops, and no ranges", "", func(w http.ResponseWriter, r *http.Request, try, at int) {
			w.Header().Set("Content-Length", fmt.Sprint(len(file)))
			w.Write(file[:min(100_000*(try+1), len(file))])
		}},
		{"slow but never silent", "", func(w http.ResponseWriter, r *http.Request, try, at int) {
			part(w, file, at)
			for i := at; i < len(file); i += 20_000 {
				w.Write(file[i:min(i+20_000, len(file))])
				w.(http.Flusher).Flush()
				time.Sleep(60 * time.Millisecond) // 0.9 s in all, three times the longest silence allowed
			}
		}},
		{"goes silent", "", func(w http.ResponseWriter, r *http.Request, try, at int) {
			part(w, file, at)
			if try > 1 {
				w.Write(file[at:])
				return
			}
			w.Write(file[at : at+50_000])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}},
		{"trouble at the site", "", func(w http.ResponseWriter, r *http.Request, try, at int) {
			if try == 1 || try == 2 {
				w.WriteHeader([]int{0, 503, 429}[try])
				return
			}
			part(w, file, at)
			w.Write(file[at:min(at+200_000, len(file))])
		}},
		{"never comes back", "stopped at 0.1 of 0.3 MB", func(w http.ResponseWriter, r *http.Request, try, at int) {
			if try > 0 {
				w.WriteHeader(503)
				return
			}
			part(w, file, at)
			w.Write(file[:100_000])
		}},
		{"gone half way", "no file named x.bin", func(w http.ResponseWriter, r *http.Request, try, at int) {
			if try > 0 {
				w.WriteHeader(404)
				return
			}
			part(w, file, at)
			w.Write(file[:100_000])
		}},
		{"wrong part", "wrong part", func(w http.ResponseWriter, r *http.Request, try, at int) {
			part(w, file, max(0, at-5))
			w.Write(file[max(0, at-5):max(100_000, at-5)])
		}},
		{"another file the second time", "damaged or has been changed", func(w http.ResponseWriter, r *http.Request, try, at int) {
			part(w, file, at)
			if try > 0 {
				w.Write(make([]byte, len(file)-at))
				return
			}
			w.Write(file[:100_000])
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			try := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				at := 0
				fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &at)
				c.serve(w, r, try, at)
				try++
			}))
			defer s.Close()
			u := &Updater{client: s.Client()}
			d := &download{u: u, base: s.URL + "/", name: f.Name, size: f.Size}
			defer d.Close()
			var got bytes.Buffer
			err := f.Copy(&got, d)
			if c.want == "" {
				if err != nil || !bytes.Equal(got.Bytes(), file) {
					t.Fatalf("after %d requests: %v, %d bytes", try, err, got.Len())
				}
				if v := u.View(); v.Got != f.Size || v.Size != f.Size {
					t.Errorf("progress says %d of %d", v.Got, v.Size)
				}
			} else if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("after %d requests: %v", try, err)
			}
		})
	}
}

// part answers a request for the rest of a file, as sites that can do so.
func part(w http.ResponseWriter, file []byte, at int) {
	w.Header().Set("Content-Length", fmt.Sprint(len(file)-at))
	if at > 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", at, len(file)-1, len(file)))
		w.WriteHeader(http.StatusPartialContent)
	}
}
