package radio

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// rig is a pretend radio on a pretend serial port.
type rig struct {
	mu    sync.Mutex
	path  string
	keyed bool
	overs int // times it was keyed
	dumb  bool
}

func (r *rig) tx() (bool, int) { r.mu.Lock(); defer r.mu.Unlock(); return r.keyed, r.overs }

func (r *rig) set(on bool) {
	if on && !r.keyed {
		r.overs++
	}
	r.keyed = on
}

// newRig starts one that speaks Yaesu's language, or with icom an IC-7300's,
// which echoes what it is sent, as it does when told to.
func newRig(t *testing.T, icom bool) *rig {
	f, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { f.Close() })
	var n, unlock int32
	syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n)))
	syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock)))
	r := &rig{path: fmt.Sprintf("/dev/pts/%d", n), keyed: true}     // as if left keyed by a crash
	hold, err := os.OpenFile(r.path, os.O_RDWR|syscall.O_NOCTTY, 0) // or a close by the other end is the end of it
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { hold.Close() })
	end := byte(';')
	if icom {
		end = 0xFD
	}
	go func() {
		var got []byte
		b := make([]byte, 64)
		for {
			n, err := f.Read(b)
			if err != nil {
				return
			}
			got = append(got, b[:n]...)
			for {
				i := bytes.IndexByte(got, end)
				if i < 0 {
					break
				}
				cmd := got[:i+1]
				r.mu.Lock()
				switch {
				case r.dumb:
				case icom:
					f.Write(cmd)
					if !bytes.HasPrefix(cmd, []byte{0xFE, 0xFE, 0x94, 0xE0, 0x1C, 0}) {
						break
					}
					if len(cmd) == 7 {
						f.Write([]byte{0xFE, 0xFE, 0xE0, 0x94, 0x1C, 0, 0, 0xFD})
					} else {
						r.set(cmd[6] == 1)
						f.Write([]byte{0xFE, 0xFE, 0xE0, 0x94, 0xFB, 0xFD})
					}
				case string(cmd) == "TX1;":
					r.set(true)
				case string(cmd) == "TX0;":
					r.set(false)
				case string(cmd) == "ID;":
					f.Write([]byte("ID0460;"))
				}
				r.mu.Unlock()
				got = append([]byte(nil), got[i+1:]...)
			}
		}
	}()
	return r
}

func TestCat(t *testing.T) {
	for _, make := range []string{"yaesu", "icom"} {
		r := newRig(t, make == "icom")
		c := Config{PTT: "cat", Cat: make, ComPort: r.path}
		c.Defaults()
		if err := c.Check(); err != nil {
			t.Fatal(err)
		}
		k, err := startKeyer(c, func(s string) { t.Log(s) })
		if err != nil {
			t.Fatal(make, err)
		}
		if on, _ := r.tx(); on {
			t.Error(make, "left keyed from before")
		}
		if _, err := startKeyer(c, nil); err == nil || !strings.Contains(err.Error(), "Another program") {
			t.Error("the same port was opened twice:", err)
		}
		say := func(c net.Conn, s string) {
			fmt.Fprintln(c, s)
			b := [64]byte{}
			if n, _ := c.Read(b[:]); string(b[:n]) != "RPRT 0\n" {
				t.Errorf("%s: %q", s, b[:n])
			}
			time.Sleep(50 * time.Millisecond)
		}
		conn, err := net.Dial("tcp", k.addr())
		if err != nil {
			t.Fatal(err)
		}
		say(conn, "T 1")
		if on, _ := r.tx(); !on {
			t.Error(make, "did not key")
		}
		say(conn, "T 0")
		if on, _ := r.tx(); on {
			t.Error(make, "stayed keyed")
		}
		say(conn, "T 1")
		conn.Close() // as when the modem is killed
		time.Sleep(100 * time.Millisecond)
		if on, _ := r.tx(); on {
			t.Error(make, "stayed keyed when the modem went")
		}
		k.Close()
		r.mu.Lock()
		r.dumb = true
		r.mu.Unlock()
		if _, err := startKeyer(c, nil); err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Error("a silent radio:", err)
		}
	}
}

// A message crosses between two HF stations whose radios are keyed by
// command, and the one that is switched off lets go of its port.
func TestHFByCommand(t *testing.T) {
	bin := modem(t)
	w := airtest.New(t, 150)
	ra, rb := newRig(t, false), newRig(t, true)
	al, a, ak := bare(t, "QK1AAA", bin, core.Client, Config{Band: "hf", Audio: w.Addr(), PTT: "cat", Cat: "yaesu", ComPort: ra.path})
	_, _, _ = bare(t, "QK2BBB", bin, core.Client, Config{Band: "hf", Audio: w.Addr(), PTT: "cat", Cat: "icom", ComPort: rb.path})
	took := soon(t, "they meet", 90*time.Second, al, func() bool { return len(a.Snapshot().Neighbors) > 0 })
	t.Logf("met in %.0f s", took.Seconds())
	var it *core.Item
	al.Do(func() { it, _ = a.Compose(core.MustAddr("QK2BBB"), "Hello", "First words by HF.") })
	took = soon(t, "the message is delivered", 90*time.Second, al, func() bool { return it.Status == core.Delivered })
	t.Logf("delivered in %.0f s", took.Seconds())
	// A long one: its pieces go in runs, each in one transmission.
	_, before := ra.tx()
	al.Do(func() {
		var words strings.Builder
		for i := 0; i < 500; i++ {
			fmt.Fprintf(&words, "%x ", i*i*7919)
		}
		it, _ = a.Compose(core.MustAddr("QK2BBB"), "Long", words.String())
	})
	took = soon(t, "the long message is delivered", 150*time.Second, al, func() bool { return it.Status == core.Delivered })
	_, after := ra.tx()
	t.Logf("%d characters delivered in %.0f s, in %d transmissions", len(it.Mail.Body), took.Seconds(), after-before)
	if _, n := ra.tx(); n < 2 {
		t.Errorf("the Yaesu was keyed %d times", n)
	}
	if _, n := rb.tx(); n < 2 {
		t.Errorf("the Icom was keyed %d times", n)
	}
	ak[0].Rest(true)
	time.Sleep(time.Second)
	if on, _ := ra.tx(); on {
		t.Error("keyed while switched off")
	}
	p, err := openCat(ra.path, 38400)
	if err != nil {
		t.Fatal("the port is still held:", err)
	}
	p.Close()
	if s, ok := ak[0].Status(); ok || !strings.Contains(s, "Switched off") {
		t.Error(s, ok)
	}
	ak[0].Rest(false)
	soon(t, "the modem is back", 20*time.Second, al, func() bool { return ak[0].Up() })
}

// Two interfaces of one kind keep their radios when Linux numbers them the
// other way round.
func TestSockets(t *testing.T) {
	old := sysClass
	defer func() { sysClass = old }()
	lay := func(one, two string) {
		sysClass = t.TempDir()
		dev := filepath.Join(sysClass, "devices/usb1/1-1")
		for n, s := range map[string]string{"1": one, "2": two} {
			card := filepath.Join(dev, s, s+":1.0/sound/card"+n)
			os.MkdirAll(card, 0o700)
			id := "Device"
			if n == "2" {
				id = "Device_1"
			}
			os.WriteFile(filepath.Join(card, "id"), []byte(id+"\n"), 0o600)
			hid := filepath.Join(dev, s, s+":1.3/0003/hidraw/hidraw"+n)
			os.MkdirAll(hid, 0o700)
			os.MkdirAll(filepath.Join(sysClass, "sound"), 0o700)
			os.MkdirAll(filepath.Join(sysClass, "hidraw"), 0o700)
			os.Symlink(card, filepath.Join(sysClass, "sound/card"+n))
			os.Symlink(hid, filepath.Join(sysClass, "hidraw/hidraw"+n))
		}
	}
	lay("1-1.2", "1-1.3")
	c := Config{In: "plughw:CARD=Device_1,DEV=0", Out: "plughw:CARD=Device_1,DEV=0", PTT: "cm108"}
	c.Settle(Config{})
	if c.InAt != "usb:1-1.3/plughw:CARD=@,DEV=0" || c.chip() != "usb:1-1.3" {
		t.Fatalf("%+v", c)
	}
	lay("1-1.3", "1-1.2")
	c.Refresh()
	if c.In != "plughw:CARD=Device,DEV=0" {
		t.Error(c.In)
	}
	got, err := (&Link{cfg: c}).found()
	if err != nil || got.Chip != "/dev/hidraw1" || got.Out != "plughw:CARD=Device,DEV=0" {
		t.Errorf("%+v %v", got, err)
	}
	lay("1-1.4", "1-1.2")
	if _, err := (&Link{cfg: c}).found(); err == nil {
		t.Error("an interface that is not there was found")
	}
}
