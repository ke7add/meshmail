// Package radio connects Meshmail to a real modem. The built-in choice is
// modem73, which Meshmail unpacks and runs itself; any other modem that
// offers KISS over TCP (Dire Wolf, for one) can be used at its address.
//
// Nothing here keys a radio on its own. A frame is sent only when the mesh
// asks for one, and the mesh asks only while the owner's transmit switch is on.
package radio

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"meshmail/core"
	"meshmail/exe"
)

// Config is what the owner chooses on the Radio screen.
type Config struct {
	Kind    string `json:"kind"`    // "builtin" (modem73 run by Meshmail) or "kiss" (a modem at Addr)
	Addr    string `json:"addr"`    // host:port of a KISS modem, for kind "kiss"
	In      string `json:"in"`      // sound card the radio's receive audio comes in on
	Out     string `json:"out"`     // sound card the transmit audio goes out on
	PTT     string `json:"ptt"`     // none, cm108, com or vox
	ComPort string `json:"comPort"` // serial port for PTT "com"
	ComLine string `json:"comLine"` // rts, dtr or both, "-" in front inverts
	Gpio    int    `json:"gpio"`    // CM108 pin, 3 on nearly every interface
	TxLevel int    `json:"txLevel"` // transmit audio, 5 to 100 percent
	TxDelay int    `json:"txDelay"` // ms between keying and data, 250 to 2500
	VoxLead int    `json:"voxLead"` // VOX only: ms of tone before a frame, 50 to 2000; 0 means the usual 550
	VoxTail int    `json:"voxTail"` // VOX only: ms of tone after a frame, 50 to 2000; 0 means the usual 500
	Wide6   bool   `json:"wide6"`   // this radio's connection passes audio up to 6.3 kHz, so the wide layout may be used
	Center  int    `json:"center"`  // Hz, the middle of the 2.4 kHz signal; 0 means the usual 2400 (1500 before 0.3.17). Every station must agree
	Sense   bool   `json:"sense"`   // hold off while the receiver's audio shows anything on the channel
	CWID    bool   `json:"cwId"`    // send the callsign in Morse about every 10 minutes while the station transmits
	FastAt  int    `json:"fastAt"`  // dB at which the far station must hear us for the fastest step; 0 means the usual 20

	// From 0.3.25, for a station with several radios, and for HF.
	Name    string `json:"name"`    // what the owner calls this radio
	Band    string `json:"band"`    // "hf" for the sturdy modes HF needs; "" for FM on VHF and UHF
	Group   string `json:"group"`   // from 0.3.28: "uhf", "low" (6 m), or "" for the VHF high band. Kept apart from Band, which older versions check
	Off     bool   `json:"off"`     // the modem does not run, so other programs can use the radio
	Mute    bool   `json:"mute"`    // listen only, whatever the station's own transmit switch says
	Turns   bool   `json:"turns"`   // never send while another radio of this station with this set is sending or listening for an answer
	Chip    string `json:"chip"`    // which CM108 chip keys it; "" is the first one found
	Cat     string `json:"cat"`     // for PTT "cat": yaesu, kenwood, icom, or rigctld (at Addr)
	CatBaud int    `json:"catBaud"` // speed of the command port; 0 means the usual one for the make
	CatAddr string `json:"catAddr"` // Icom's address of the radio, two hex digits

	InAt  string `json:"inAt"`  // the USB socket of the card in In, when that is known
	OutAt string `json:"outAt"` // and of the one in Out

	Slot  int    `json:"-"` // which of the station's radios this is, from 0
	Alone bool   `json:"-"` // it is the station's only radio
	Call  string `json:"-"` // the station's callsign, which modem73 puts in every frame's header
	Audio string `json:"-"` // tests only: "tcp:host:port" in place of sound cards
}

// Defaults fills in what was left empty.
func (c *Config) Defaults() {
	if c.Kind == "" {
		c.Kind = "builtin"
	}
	if c.In == "" {
		c.In = "default"
	}
	if c.Out == "" {
		c.Out = "default"
	}
	if c.PTT == "" {
		c.PTT = "none"
	}
	if c.ComLine == "" {
		c.ComLine = "rts"
	}
	if c.Gpio == 0 {
		c.Gpio = 3
	}
	if c.TxLevel == 0 {
		c.TxLevel = 60
	}
	if c.TxDelay == 0 {
		c.TxDelay = 300
	}
	if c.PTT == "cat" && c.Cat == "" {
		c.Cat = "yaesu"
	}
	if c.Cat == "icom" && c.CatAddr == "" {
		c.CatAddr = "94" // the IC-7300 as it leaves the factory
	}
}

// The VOX tone ahead of a frame is there to key the transmitter before the
// data starts, and the tone after it to keep it keyed to the end. modem73's
// own figures are generous. Both can be set, so that they can be shortened
// for an interface that keys quickly: every transmission is that much
// shorter, and other stations are deaf to it for less time at its start.
func (c *Config) voxLead() time.Duration {
	if c.VoxLead == 0 {
		return 550 * time.Millisecond
	}
	return time.Duration(c.VoxLead) * time.Millisecond
}

func (c *Config) voxTail() time.Duration {
	if c.VoxTail == 0 {
		return 500 * time.Millisecond
	}
	return time.Duration(c.VoxTail) * time.Millisecond
}

func (c *Config) fastAt() float64 {
	if c.FastAt == 0 {
		// 64-QAM held at 19.5 dB between two TK-790H on 30 Dec 2026, with
		// about one frame in eight sent twice. 20 leaves a little room.
		return 20
	}
	return float64(c.FastAt)
}

// Check says what is wrong with a configuration, in words for the screen.
func (c *Config) Check() error {
	switch {
	case c.Kind != "builtin" && c.Kind != "kiss":
		return errors.New("Choose which modem to use.")
	case c.Kind == "kiss" && c.Addr == "":
		return errors.New("Enter the modem's address, such as 127.0.0.1:8001.")
	case c.PTT != "none" && c.PTT != "cm108" && c.PTT != "com" && c.PTT != "vox" && c.PTT != "cat":
		return errors.New("Choose how the radio is keyed.")
	case c.PTT == "com" && c.ComPort == "":
		return errors.New("Enter the serial port that keys the radio, such as COM4.")
	case c.Band != "" && c.Band != "hf":
		return errors.New("Choose which bands the radio is for.")
	case c.Group != "" && c.Group != "uhf" && c.Group != "low":
		return errors.New("Choose which bands the radio is for.")
	case c.Band == "hf" && c.Kind != "builtin":
		return errors.New("HF works with the built-in modem only.")
	case len([]rune(c.Name)) > 20:
		return errors.New("The radio's name can have 20 characters at most.")
	case c.PTT == "cat" && c.Cat != "yaesu" && c.Cat != "kenwood" && c.Cat != "icom" && c.Cat != "rigctld":
		return errors.New("Choose which commands the radio takes.")
	case c.PTT == "cat" && c.Cat != "rigctld" && c.ComPort == "":
		return errors.New("Enter the serial port the radio takes commands on, such as COM5.")
	case c.PTT == "cat" && c.Cat == "rigctld" && !hostPort(c.Addr):
		return errors.New("Enter the address of rigctld, such as 127.0.0.1:4532.")
	case c.CatBaud != 0 && c.CatBaud != 4800 && c.CatBaud != 9600 && c.CatBaud != 19200 && c.CatBaud != 38400 && c.CatBaud != 57600 && c.CatBaud != 115200:
		return errors.New("The command speed must be 4800, 9600, 19200, 38400, 57600 or 115200.")
	case c.PTT == "cat" && c.Cat == "icom" && !icomAddr(c.CatAddr):
		return errors.New("The radio's CI-V address is two characters, such as 94 for the IC-7300.")
	case c.ComLine != "rts" && c.ComLine != "dtr" && c.ComLine != "both" && c.ComLine != "-rts" && c.ComLine != "-dtr" && c.ComLine != "-both":
		return errors.New("The serial line must be rts, dtr or both.")
	case c.Gpio < 1 || c.Gpio > 8:
		return errors.New("The CM108 pin must be 1 to 8.")
	case c.TxLevel < 5 || c.TxLevel > 100:
		return errors.New("The transmit level must be 5 to 100.")
	case c.TxDelay < 20 || c.TxDelay > 2500:
		return errors.New("The key-up delay must be 20 to 2500 ms.")
	case c.VoxLead != 0 && (c.VoxLead < 50 || c.VoxLead > 2000) || c.VoxTail != 0 && (c.VoxTail < 50 || c.VoxTail > 2000):
		return errors.New("The VOX lead and tail must be 50 to 2000 ms.")
	case c.Center != 0 && (c.Center < 1500 || c.Center > 5100 || c.Center%300 != 0):
		// The modem only works with its carriers on a 300 Hz grid: 3500 Hz was tried and is deaf.
		return errors.New("The centre frequency must be a multiple of 300 from 1500 to 5100 Hz.")
	case c.FastAt != 0 && (c.FastAt < 15 || c.FastAt > 40):
		return errors.New("The signal needed for the fastest step must be 15 to 40 dB.")
	}
	for _, s := range []string{c.In, c.Out, c.ComPort, c.Addr, c.Name, c.Chip} {
		if strings.ContainsAny(s, "\r\n\x00") || len(s) > 200 {
			return errors.New("That name has characters that cannot be used.")
		}
	}
	return nil
}

func hostPort(s string) bool {
	h, p, err := net.SplitHostPort(s)
	return err == nil && h != "" && p != ""
}

func icomAddr(s string) bool {
	n, err := strconv.ParseUint(s, 16, 8)
	return err == nil && len(s) == 2 && n >= 2 && n <= 0xDF
}

// ---- modes ----

// A mode is how one frame goes on the air. modem73's receiver decodes every
// mode at once, so the sender is free to choose per frame.
type mode struct {
	name    string
	oper    int           // modem73's operating mode number
	room    int           // largest frame it carries, in bytes
	symbols int           // OFDM symbols of data
	fixed   time.Duration // for the wide layout: the whole frame's length, lead-in included
}

// The ladder. Short control frames always use the sturdiest mode. Mail uses
// a sturdy mode unless the mesh has measured a strong signal ("wide" in the
// mesh's words), when it uses a faster one.
var (
	modeSmall = mode{"QPSK 1/2 short", 1 << 4, 126, 4, 0}
	modeSure  = mode{"QPSK 1/2", 1<<4 | 1, 510, 16, 0}
	modeSureL = mode{"8PSK 2/3", 2<<4 | 1<<1 | 1, 1363, 22, 0}
	modeHalfS = mode{"QAM16 1/2 short", 3 << 4, 254, 4, 0}
	modeFastS = mode{"QAM16 2/3 short", 3<<4 | 1<<1, 339, 4, 0}
	modeFast  = mode{"QAM64 2/3 short", 4<<4 | 1<<1, 1363, 11, 0}
	modeFastN = mode{"QAM64 2/3", 4<<4 | 1<<1 | 1, 2728, 22, 0}
)

func pick(n int, fast bool) mode {
	switch {
	case n <= modeSmall.room:
		return modeSmall
	case fast && n <= modeFastS.room:
		return modeFastS
	case fast && n <= modeFast.room:
		return modeFast
	case fast:
		return modeFastN
	case n <= modeSure.room:
		return modeSure
	}
	return modeSureL
}

// DefaultCenter is where the standard signal sits in the audio unless set.
const DefaultCenter = 2400

func (c Config) center() int {
	if c.Band == "hf" {
		return 1500 // see hf.go
	}
	if c.Center == 0 {
		return DefaultCenter
	}
	return c.Center
}

// The wide layout's steps, sturdiest first. Each carries the same 2,728 bytes
// as the fastest standard frame, over 300 to 6300 Hz of audio, in less time:
// the standard frame takes about 3.6 s. 0x1000 added to the mode number asks
// Meshmail's build of modem73 for the wide layout, and 0x80 for a frame of
// double length, which only the wide layout has.
//
// On the air (two Kenwood TK-790H, 30 Dec 2026) wide frames measured about
// 17.5 dB where standard ones measured 26, and 64-QAM failed every time at
// that. So each step asks for more than its author's cable tests found
// (about 7, 10 and 15 dB).
var wideModes = []mode{
	{name: "8PSK 2/3 long wide", oper: 0x1000 | 0x80 | 2<<4 | 1<<1 | 1, room: 2728, fixed: wideTime(44)},
	{name: "QAM16 2/3 long wide", oper: 0x1000 | 0x80 | 3<<4 | 1<<1 | 1, room: 2728, fixed: wideTime(32)},
	{name: "QAM64 2/3 wide", oper: 0x1000 | 4<<4 | 1<<1 | 1, room: 2728, fixed: wideTime(22)},
}

// What a station must measure on our wide frames for each step.
var wideNeeds = []float64{9.5, 13.5, 21}

// wideTime is how long a wide frame of so many data symbols lasts.
func wideTime(symbols int) time.Duration {
	return wideLead + time.Duration(symbols)*wideSymbol
}

// Wide6 says whether the owner has switched the wide layout on: this radio's
// audio connection must pass up to 6.3 kHz.
func (k *Link) Wide6() bool { return k.cfg.Wide6 && k.cfg.Kind == "builtin" && !k.cfg.hf() }

// Step6 gives the wide step, 1 to 3, for a station that measures our wide
// frames at snr dB, or 0 if even the sturdiest would not get through.
func (k *Link) Step6(snr float64) int {
	step := 0
	for i, need := range wideNeeds {
		if snr >= need {
			step = i + 1
		}
	}
	return step
}

// Send6 is Send in the wide layout, at a step from 1.
func (k *Link) Send6(data []byte, step int, done func()) {
	k.six = max(1, min(step, len(wideModes)))
	k.Send(data, true, done)
}

// Quick is the largest frame that goes in the short 16-QAM mode: 339 bytes
// in the same second and a half on the air as the smallest sturdy frame,
// where the sturdy mode needs twice as long. It needs less signal than the
// fastest step, so the mesh uses it for small frames on a middling link too.
func (k *Link) Quick() int {
	if k.cfg.Kind != "builtin" || k.cfg.hf() {
		return 0
	}
	return modeFastS.room
}

// A rung is one speed step for full-size pieces of mail: a mode, and how much
// above the "fastest step" setting the far station must report hearing us
// before it is used. Step 0 is the sturdy way and is not in the table.
//
// The table is every mode of modem73 that is not beaten by another, that is,
// none carries more per second for less signal. What each needs comes from a
// test of all 28 modes (30 Dec 2026: frames through noise with the two sound
// cards 100 ppm apart, the weakest signal with every frame intact), taken
// relative to 64-QAM 2/3, the step the setting has always named: on the air
// that step has needed about 6 dB more than the test's 13.5, and the others
// are assumed to need the same 6 dB more than their own test figure.
type rung struct {
	m    mode
	over float64 // dB above the setting; 8PSK 2/3 is a fixed 14 dB instead
}

var rungs = []rung{
	{mode{"8PSK 2/3", 2<<4 | 1<<1 | 1, 1363, 22, 0}, 0},       // 1: 3,060 bit/s
	{mode{"QAM16 2/3", 3<<4 | 1<<1 | 1, 1360, 16, 0}, -4.2},   // 2: 3,980
	{mode{"QAM64 1/2", 4<<4 | 0<<1 | 1, 2040, 22, 0}, -2.8},   // 3: 4,590
	{mode{"QAM16 5/6", 3<<4 | 3<<1 | 1, 1696, 16, 0}, -1.4},   // 4: 4,960
	{mode{"QAM64 2/3", 4<<4 | 1<<1 | 1, 2728, 22, 0}, 0},      // 5: 6,140, the fastest step before 0.3.19
	{mode{"QAM64 3/4", 4<<4 | 2<<1 | 1, 3064, 22, 0}, 1.3},    // 6: 6,900
	{mode{"QAM64 5/6", 4<<4 | 3<<1 | 1, 3400, 22, 0}, 3.8},    // 7: 7,650
	{mode{"QAM256 2/3", 5<<4 | 1<<1 | 1, 2728, 16, 0}, 5.2},   // 8: 7,980
	{mode{"QAM256 3/4", 5<<4 | 2<<1 | 1, 3064, 16, 0}, 7.7},   // 9: 8,970
	{mode{"QAM1024 2/3", 6<<4 | 1<<1 | 1, 5464, 26, 0}, 9},    // 10: 10,660
	{mode{"QAM1024 3/4", 6<<4 | 2<<1 | 1, 6136, 26, 0}, 11.7}, // 11: 11,970
	{mode{"QAM1024 5/6", 6<<4 | 3<<1 | 1, 6808, 26, 0}, 14.3}, // 12: 13,280
}

// fastStep is the step the "fastest step" setting names.
const fastStep = 5

// Short frames for the last piece of a message, which is seldom full: half
// the load in less time. Each may be used from the step whose mode it shares
// (256-QAM 5/6 has no step of its own: it needs what step 10 needs).
var shorts = []struct {
	m    mode
	from int
}{
	{mode{"8PSK 2/3 short", 2<<4 | 1<<1, 676, 11, 0}, 1},
	{modeFast, fastStep},
	{mode{"QAM64 3/4 short", 4<<4 | 2<<1, 1528, 11, 0}, 6},
	{mode{"QAM64 5/6 short", 4<<4 | 3<<1, 1696, 11, 0}, 7},
	{mode{"QAM256 2/3 short", 5<<4 | 1<<1, 1360, 8, 0}, 8},
	{mode{"QAM256 3/4 short", 5<<4 | 2<<1, 1528, 8, 0}, 9},
	{mode{"QAM256 5/6 short", 5<<4 | 3<<1, 1696, 8, 0}, 10},
	{mode{"QAM1024 2/3 short", 6<<4 | 1<<1, 2728, 13, 0}, 10},
	{mode{"QAM1024 3/4 short", 6<<4 | 2<<1, 3064, 13, 0}, 11},
	{mode{"QAM1024 5/6 short", 6<<4 | 3<<1, 3400, 13, 0}, 12},
}

// needs gives, for each step from 1, the signal the far station must report.
// They rise by at least half a decibel a step whatever the setting.
func (c Config) needs() []float64 {
	out := make([]float64, len(rungs))
	for i, r := range rungs {
		out[i] = c.fastAt() + r.over
		if i == 0 {
			out[i] = 14
		} else if out[i] < out[i-1]+0.5 {
			out[i] = out[i-1] + 0.5
		}
	}
	return out
}

// Steps is how many speed steps there are above the sturdy way.
func (k *Link) Steps() int {
	if k.cfg.Kind != "builtin" {
		return 0
	}
	if k.cfg.hf() {
		return 1
	}
	return len(rungs)
}

// FastStep is the step that small frames' quick modes and the wide layout wait for.
func (k *Link) FastStep() int {
	if k.cfg.hf() {
		return 1
	}
	return fastStep
}

// Need is the report from the far station that the table asks for before a step.
func (k *Link) Need(step int) float64 {
	if step < 1 || step > k.Steps() {
		return 0
	}
	if k.cfg.hf() {
		return hfNeed
	}
	return k.cfg.needs()[step-1]
}

// StepName is a step's mode, for the screen.
func (k *Link) StepName(step int) string {
	if k.cfg.hf() {
		return k.pick(hfSure.room, step >= 1).name
	}
	if step < 1 || step > k.Steps() {
		return modeSure.name
	}
	return rungs[step-1].m.name
}

// Frame is the size of frame to cut mail into at a speed step. Fewer, larger
// pieces matter as much as the mode's own speed, because every exchange
// costs two changes of direction.
func (k *Link) Frame(step int) int {
	if step < 1 || step > k.Steps() || k.cfg.hf() {
		return k.Largest()
	}
	return rungs[step-1].m.room
}

// Short is the largest piece of mail that goes in a short frame at a speed step.
func (k *Link) Short(step int) int {
	room := 0
	if k.cfg.hf() {
		return k.Largest()
	}
	for _, s := range shorts {
		if step >= s.from {
			room = max(room, s.m.room)
		}
	}
	return max(room, modeFastS.room)
}

// Room is the largest frame that can go at a step or below it: a piece cut
// for a step is still sent after the link has moved to another, if it fits.
// Below 0 it is the largest small frame on HF, where a piece of any step is
// of one size.
func (k *Link) Room(step int) int {
	if k.cfg.hf() {
		if step < 0 {
			return hfSureS.room
		}
		return hfSure.room
	}
	room := k.Largest()
	for i := 0; i < step && i < k.Steps(); i++ {
		room = max(room, rungs[i].m.room)
	}
	return room
}

// stepMode chooses the mode for a full-size piece at a step: of the modes
// allowed at that step that hold it, the one soonest off the air.
func stepMode(n, step int) (mode, bool) {
	var best mode
	found := false
	try := func(m mode) {
		if n <= m.room && (!found || m.airtime(0) < best.airtime(0)) {
			best, found = m, true
		}
	}
	for i := 0; i < step && i < len(rungs); i++ {
		try(rungs[i].m)
	}
	for _, s := range shorts {
		if step >= s.from {
			try(s.m)
		}
	}
	return best, found
}

// What the others must say of how they hear this station before a frame of chat
// goes in the two quick modes. Each is about 8 dB over where the mode starts
// to fail in noise alone: nobody asks for a line again but by its silence.
const (
	needHalfS = 15
	needFastS = 18
)

// ChatStep gives the quick mode for a frame of chat: -2 the one that carries
// less and holds longer, -1 the one that carries more.
func (k *Link) ChatStep(n int, snr float64) int {
	switch {
	case k.Quick() == 0 || n <= modeSmall.room:
		return 0
	case n <= modeHalfS.room && snr >= needHalfS:
		return -2
	case n > modeHalfS.room && n <= modeFastS.room && snr >= needFastS:
		return -1
	}
	return 0
}

// chatMode is the mode for a step that ChatStep gave.
func chatMode(n, step int) (mode, bool) {
	switch {
	case n <= modeSmall.room:
		return modeSmall, true
	case step == -2 && n <= modeHalfS.room:
		return modeHalfS, true
	case n <= modeFastS.room:
		return modeFastS, true
	}
	return mode{}, false
}

// SendStep is Send for a full-size piece of mail at a speed step from 1.
//
// A piece with more to follow is not sent yet. It is kept, the caller is told
// it has gone, and when the piece after it comes they are handed to the modem
// together, which sends them in one transmission (see modem/wide_apply.py):
// the key-up, the VOX tone and the tail are paid once for the run, not once a
// piece. If nothing follows after all, the kept pieces go by themselves.
func (k *Link) SendStep(data []byte, step int, more bool, done func()) {
	m, ok := k.stepMode(len(data), step)
	if step < 0 && k.Quick() > 0 {
		m, ok = chatMode(len(data), step)
	}
	if k.cfg.Kind != "builtin" {
		k.Send(data, step >= k.FastStep(), done)
		return
	}
	k.mu.Lock()
	chain := more && k.ctl != nil && k.ok
	k.mu.Unlock()
	if !ok {
		m = k.pick(len(data), step >= k.FastStep()) // a sturdy piece: these are kept and sent together too
	}
	if !chain {
		if ok {
			k.stepped = &m
		}
		k.Send(data, step >= k.FastStep(), done)
		return
	}
	// Handed to the modem at once, marked as followed by another (0x2000):
	// it keys up now, so that other stations hear the channel taken, and
	// holds the key until the frame after this one has gone too.
	k.mu.Lock()
	ctl := k.ctl
	if time.Now().After(k.chainUntil.Add(5 * time.Second)) {
		k.chainAir = 0
	}
	k.chainAir += k.onAir(m)
	k.chainUntil = time.Now().Add(1200 * time.Millisecond)
	k.mu.Unlock()
	buf := append([]byte(nil), data...)
	k.inOrder(func() { ctl.tx(buf, m.oper|0x2000) })
	k.l.After(15*time.Millisecond, done)
}

// inOrder runs what is handed to the modem one after another, in the order
// given, without holding up the station's own loop.
func (k *Link) inOrder(f func()) {
	k.txMu.Lock()
	defer k.txMu.Unlock()
	k.txQ = append(k.txQ, f)
	if k.txRun {
		return
	}
	k.txRun = true
	go func() {
		for {
			k.txMu.Lock()
			if len(k.txQ) == 0 {
				k.txRun = false
				k.txMu.Unlock()
				return
			}
			f := k.txQ[0]
			k.txQ = k.txQ[1:]
			k.txMu.Unlock()
			f()
		}
	}()
}

// heldFrame is a frame kept until the one that follows it in a run arrives.
type heldFrame struct {
	data []byte
	m    mode
}

// StepAirtime is how long a full-size piece at a speed step holds the channel.
func (k *Link) StepAirtime(n, step int) time.Duration {
	if m, ok := k.stepMode(n, step); ok && k.cfg.Kind == "builtin" {
		return k.onAir(m)
	}
	return k.Airtime(n, false)
}

// Hang is how long this station's transmitter stays on the air after the
// end of a frame, which other stations must let pass before they answer. An
// interface that keys from the audio holds on for modem73's 500 ms tail and
// then its own release time; one keyed directly lets go at once.
func (k *Link) Hang() time.Duration {
	if k.cfg.PTT == "vox" {
		// The tail tone, then the interface's own release time.
		return k.cfg.voxTail() + 200*time.Millisecond
	}
	return 60 * time.Millisecond
}

// Lag is how long after the end of a frame the modem hands it over, which
// is time a waiting station has already spent. The modem inside this program
// does so within a few hundredths of a second (modem/early_apply.py); it took
// 0.55 s up to 0.3.28. An outside one is taken to be like that still.
func (k *Link) Lag() time.Duration {
	if k.cfg.Kind == "builtin" {
		return 0
	}
	return 400 * time.Millisecond
}

// Rate says how fast mail may go to a station that reports hearing this
// one at snr dB. The steps are first guesses, set with room to spare, and
// are to be tuned from what stations report on the air:
//
//	0  under 14 dB   QPSK 1/2, pieces of 510 bytes
//	1  14 dB and up  8PSK 2/3, pieces of 1,024 bytes
//	2  24 dB and up  64-QAM 2/3, pieces of 1,024 bytes
//
// In software 8PSK 2/3 decodes at 7 dB and 64-QAM 2/3 does not; real radios
// are harsher. A step that fails is given up for a while by the mesh.
func (k *Link) Rate(snr float64) int {
	if k.cfg.Kind != "builtin" {
		return 0
	}
	if k.cfg.hf() {
		if snr >= hfNeed {
			return 1
		}
		return 0
	}
	step := 0
	for i, need := range k.cfg.needs() {
		if snr >= need {
			step = i + 1
		}
	}
	return step
}

// Largest is the biggest frame the mesh should make for this modem. On the
// first test on the air (two TK-790H, 20 dB, 29 Dec 2026) frames in QPSK 1/2
// arrived at once, and 1,024-byte frames in 8PSK 2/3 and 64-QAM 2/3 never
// did, so mail is cut to fit QPSK 1/2 until faster modes are proven on air.
func (k *Link) Largest() int {
	if k.cfg.Kind != "builtin" {
		return core.LongFrame
	}
	return modeSure.room
}

// An OFDM symbol with its guard, and the sync and header ahead of the data.
const (
	symbolTime = 146 * time.Millisecond
	leadTime   = 680 * time.Millisecond
	// The wide layout's symbols are shorter. Measured from the modem's own count of samples.
	wideSymbol = 56667 * time.Microsecond
	wideLead   = 227 * time.Millisecond
)

func (m mode) airtime(txDelay time.Duration) time.Duration {
	if m.fixed > 0 {
		return txDelay + m.fixed
	}
	return txDelay + leadTime + time.Duration(m.symbols)*symbolTime
}

// fastMode reports whether a received operating mode is one of the fast ones.
func fastMode(oper int) bool { return oper>>4&7 >= 3 }

// ---- the link ----

// Link is a modem on a real radio. It implements core.Modem.
type Link struct {
	l   *core.Loop
	cfg Config
	bin string // unpacked modem73, for kind "builtin"

	mu      sync.Mutex
	status  string
	ok      bool
	stopped bool
	rested  bool   // switched off by the owner: no modem runs, and the radio's ports are free
	wrong   string // the modem took another sound card than the one chosen
	turned  *keyer // keys the radio by command, for PTT "cat"
	cmd     *exec.Cmd
	kiss    net.Conn
	ctl     *control
	lines   []string // the modem's own last words
	heard   rxInfo
	heardN  int // signal reports received from the modem
	usedN   int // and how many of them a frame has taken
	chBusy  bool
	ptt     bool
	carrier time.Time // a frame is arriving until then
	rxNow   bool      // the modem says a frame is arriving
	level   float64

	// From Meshmail's own addition to modem73's status. Absent with a modem
	// that lacks it.
	live      bool      // the modem reports them
	liveLevel float64   // receive audio right now, dBFS
	quiet     int       // ms since the audio was last over the modem's carrier threshold, or a tone was heard
	loudSince time.Time // since when it has been over without a break
	stuck     bool      // over for so long that it must be an open squelch, not a signal
	hiss      hiss      // what the hiss of an open squelch says
	hissNow   float64

	// touched only on the loop
	six        int           // the frame being handed to Send goes in the wide layout, at this step
	stepped    *mode         // the frame being handed to Send goes in this mode
	held       []heldFrame   // pieces of a run waiting for the one that follows
	chainAir   time.Duration // airtime of the pieces handed over in the transmission under way (under mu)
	chainUntil time.Time     // the next piece of this station's own run is expected before then (under mu)
	txMu       sync.Mutex
	txQ        []func()
	txRun      bool
	heldN      int
	rx         func(core.Rx)
	sending    bool
	n          int
}

type rxInfo struct {
	at   time.Time
	snr  float64
	oper int
	ofdm bool
	six  bool // in the wide layout
}

// New prepares a link. bin is the unpacked modem73 program, or "" for kind "kiss".
func New(l *core.Loop, cfg Config, bin string) *Link {
	cfg.Defaults()
	return &Link{l: l, cfg: cfg, bin: bin, status: "Starting the modem", rested: cfg.Off}
}

// Up says whether the modem is running, so that a frame would be sent.
func (k *Link) Up() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.ok
}

// Rest stops the modem and lets go of the radio's port and sound, or starts
// it again. Other radios of the station carry on.
func (k *Link) Rest(off bool) {
	k.mu.Lock()
	same := k.rested == off
	k.rested, k.cfg.Off = off, off
	kiss, ctl, cmd, cat := k.kiss, k.ctl, k.cmd, k.turned
	k.mu.Unlock()
	if same || !off {
		return
	}
	k.hangUp(kiss, ctl, cmd, cat)
}

func (k *Link) hangUp(kiss net.Conn, ctl *control, cmd *exec.Cmd, cat *keyer) {
	if cat != nil {
		cat.Close() // first, so that the radio is back on receive
	}
	if kiss != nil {
		kiss.Close()
	}
	if ctl != nil {
		ctl.c.Close()
	}
	kill(cmd)
}

// CanWide is false for now. The mesh turns the fast modes on when it hears
// the other station strongly, but a link can be strong one way and weak the
// other: on the first test on the air one end read 20 dB and the other 6 dB,
// and every fast frame was lost. Until the far end's own reading is used,
// everything goes in the sturdy modes.
func (k *Link) CanWide() bool { return false }

func (k *Link) SetReceiver(f func(core.Rx)) { k.rx = f }

// Busy is true while anyone, this station included, is on the channel.
func (k *Link) Busy() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if time.Now().Before(k.chainUntil) {
		return false // this station's own run of pieces: the next one may follow
	}
	return k.sending || k.chBusy || k.ptt || k.rxNow || k.hiss.taken || time.Now().Before(k.carrier) || k.heardAudio()
}

// heardAudio reports that the receiver is passing sound right now, when the
// owner has asked for that to hold transmissions off. With the radio's
// squelch closed on an empty channel, sound means a signal of any kind: the
// first second of another Meshmail station keying up, which the modem cannot
// yet recognise, but also voice or packet. A receiver that never goes quiet
// has its squelch open, and is then not believed. Called with the lock held.
func (k *Link) heardAudio() bool {
	return k.cfg.Sense && !k.cfg.hf() && k.live && !k.stuck && !k.ptt && k.quiet < 250
}

// Sense is for the Radio screen: whether the modem reports the channel's
// sound, the level now, how long it has been quiet, and whether it never is.
func (k *Link) Sense() (live bool, level float64, quietMs int, stuck bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.live, k.liveLevel, k.quiet, k.stuck
}

// Squelch says whether the squelch has shown itself to be open, how loud the
// hiss of an empty channel is, and how loud it is now, in dBFS (0: not known).
func (k *Link) Squelch() (open bool, idle, now float64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.hiss.open, k.hiss.idle, k.hissNow
}

// Airtime and Slack let the mesh time a real radio, which is slower to turn
// round than the simulated one.
func (k *Link) Airtime(n int, wide bool) time.Duration {
	if k.cfg.Kind != "builtin" {
		return 500*time.Millisecond + time.Duration(n+20)*8*time.Second/1200 // 1200 baud packet
	}
	m := k.pick(n, wide)
	if n > m.room && !k.cfg.hf() {
		// Bigger than the old fastest frame: one of the upper steps' frames.
		if big, ok := stepMode(n, len(rungs)); ok {
			m = big
		}
	}
	return k.onAir(m)
}

// onAir is how long a frame in a mode holds the channel, keying included.
func (k *Link) onAir(m mode) time.Duration {
	d := m.airtime(time.Duration(k.cfg.TxDelay) * time.Millisecond)
	if k.cfg.PTT == "vox" {
		d += k.cfg.voxLead() + k.cfg.voxTail() // modem73 sends a tone first and holds on after
	}
	return d
}

// Slack is spare time allowed for an answer. It was two seconds while the
// modem made every station wait a second after each frame it heard.
func (k *Link) Slack() time.Duration { return time.Second }

// Status says how the modem is, in words for the screen.
func (k *Link) Status() (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.status, k.ok
}

// Detail is for the Radio screen: the modem's last lines, and the receive level.
func (k *Link) Detail() (lines []string, level float64, keyed bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.lines...), k.level, k.ptt
}

func (k *Link) set(s string, ok bool) {
	k.mu.Lock()
	k.status, k.ok = s, ok
	k.mu.Unlock()
}

func (k *Link) note(s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	k.mu.Lock()
	k.lines = append(k.lines, s)
	if len(k.lines) > 40 {
		k.lines = k.lines[len(k.lines)-40:]
	}
	k.mu.Unlock()
}

// SetLevel changes the transmit audio level, 5 to 100, without restarting the
// modem. It may be called from any goroutine. A modem that restarts later
// starts at this level too.
func (k *Link) SetLevel(pct int) bool {
	pct = max(5, min(100, pct))
	k.mu.Lock()
	ctl := k.ctl
	k.cfg.TxLevel = pct
	k.mu.Unlock()
	return ctl != nil && ctl.drive(pct)
}

// Level is the transmit audio level now in use.
func (k *Link) Level() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.cfg.TxLevel
}

// Send hands one frame to the modem. done runs on the loop when the
// transmission has ended, or was lost.
func (k *Link) Send(data []byte, wide bool, done func()) {
	k.n++
	n := k.n
	finished := false
	finish := func() {
		if !finished {
			finished = true
			k.mu.Lock()
			if k.n == n {
				k.sending = false
			}
			k.mu.Unlock()
			done()
		}
	}
	k.mu.Lock()
	ctl, kiss := k.ctl, k.kiss
	up := k.ok
	k.sending = true
	k.mu.Unlock()
	if !up || kiss == nil {
		// No modem, so the frame is simply lost, as on a dead channel.
		k.l.After(time.Second, finish)
		return
	}
	six, stepped := k.six, k.stepped
	k.six, k.stepped = 0, nil
	held := k.held
	k.held = nil
	k.heldN++
	if six > 0 && len(data) > wideModes[six-1].room {
		six = 0
	}
	air := k.Airtime(len(data), wide)
	if stepped != nil {
		air = k.onAir(*stepped)
	}
	if six > 0 {
		air = wideModes[six-1].airtime(time.Duration(k.cfg.TxDelay) * time.Millisecond)
	}
	if ctl == nil && data == nil {
		k.l.After(0, finish)
		return
	}
	if ctl == nil {
		kiss.SetWriteDeadline(time.Now().Add(3 * time.Second))
		kiss.Write(kissFrame(data))
		k.l.After(air, finish)
		return
	}
	m := k.pick(len(data), wide)
	if stepped != nil {
		m = *stepped
	}
	if six > 0 {
		m = wideModes[six-1]
	}
	buf := append([]byte(nil), data...)
	k.mu.Lock()
	air += k.chainAir // the pieces already handed over in this transmission
	k.chainAir = 0
	k.mu.Unlock()
	k.inOrder(func() {
		// Frames kept from a run go first, each marked as followed by
		// another (0x2000), so that all leave in one transmission.
		ok := true
		for i, h := range held {
			mark := 0x2000
			if i == len(held)-1 && data == nil {
				mark = 0
			}
			ok = ok && ctl.tx(h.data, h.m.oper|mark)
			air += k.onAir(h.m)
		}
		if data == nil {
			air -= k.Airtime(0, false)
		} else {
			ok = ok && ctl.tx(buf, m.oper)
		}
		ok = ok && ctl.waitSent(air+12*time.Second)
		if !ok {
			time.Sleep(time.Second)
		}
		k.l.Post(finish)
	})
}

func (k *Link) recPath() string {
	name := "receive-audio.wav"
	if k.cfg.Slot > 0 {
		name = "receive-audio-" + strconv.Itoa(k.cfg.Slot+1) + ".wav"
	}
	return filepath.Join(filepath.Dir(k.bin), name)
}

// Record has the built-in modem write the last 40 seconds of receive audio,
// as it came from the sound card, to a WAV file, and gives the file's path.
// It is for finding out why frames fail on a real radio. Nothing is sent.
func (k *Link) Record() (string, error) {
	k.mu.Lock()
	up := k.ok && k.cfg.Kind == "builtin" && k.bin != ""
	k.mu.Unlock()
	if !up {
		return "", errors.New("The built-in modem is not running.")
	}
	path := k.recPath()
	os.Remove(path)
	if err := os.WriteFile(path+".ask", nil, 0o600); err != nil {
		return "", err
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if st, err := os.Stat(path); err == nil && st.Size() > 44 {
			return path, nil
		}
	}
	os.Remove(path + ".ask")
	return "", errors.New("The modem did not write a recording.")
}

// Stop ends the link and the modem it started.
func (k *Link) Stop() {
	k.mu.Lock()
	k.stopped = true
	kiss, ctl, cmd, cat := k.kiss, k.ctl, k.cmd, k.turned
	k.mu.Unlock()
	k.hangUp(kiss, ctl, cmd, cat)
}

// Run starts the modem, and keeps it running, until Stop. onUp runs on the
// loop each time the modem becomes ready.
func (k *Link) Run(onUp func()) {
	for {
		k.mu.Lock()
		rest, over := k.rested, k.stopped
		k.mu.Unlock()
		if over {
			return
		}
		if rest {
			k.set("Switched off. Its port and sound are free for other programs.", false)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		k.set("Starting the modem", false)
		err := k.once(onUp)
		k.mu.Lock()
		stop, rest := k.stopped, k.rested
		k.kiss, k.ctl, k.ok = nil, nil, false
		k.live, k.rxNow = false, false
		k.chBusy, k.ptt = false, false
		cmd := k.cmd
		k.cmd = nil
		k.mu.Unlock()
		kill(cmd)
		if stop {
			return
		}
		if rest {
			continue
		}
		k.set(err.Error(), false)
		for i := 0; i < 15 && !rest; i++ {
			time.Sleep(200 * time.Millisecond)
			k.mu.Lock()
			rest = k.rested || k.stopped
			k.mu.Unlock()
		}
	}
}

func (k *Link) once(onUp func()) error {
	kissAddr, ctlAddr := k.cfg.Addr, ""
	var gone chan struct{} // closed when the modem Meshmail started has exited
	if k.cfg.Kind == "builtin" {
		if k.bin == "" {
			return errors.New("This build of SkyHop73 has no built-in modem for this kind of computer. Choose “Another modem” and give its address.")
		}
		var use Config
		var err error
		if use, err = k.found(); err != nil {
			return err
		}
		if use.PTT == "cat" && use.Cat != "rigctld" {
			key, err := startKeyer(use, k.note)
			if err != nil {
				return err
			}
			k.mu.Lock()
			k.turned = key
			k.mu.Unlock()
			defer func() {
				key.Close()
				k.mu.Lock()
				k.turned = nil
				k.mu.Unlock()
			}()
			use.Addr = key.addr()
		}
		kp, cp, err := freePorts()
		if err != nil {
			return err
		}
		var out io.ReadCloser
		cmd, err := exe.Start(k.bin, func(p string) *exec.Cmd {
			cmd := exec.Command(p, use.args(kp, cp)...)
			cmd.Env = append(os.Environ(), "MESHMAIL_REC="+k.recPath()) // see modem/wide_apply.py
			if k.Wide6() {
				cmd.Env = append(cmd.Env, "MESHMAIL_WIDE=1") // see modem/build.sh
			}
			hide(cmd)
			out, _ = cmd.StdoutPipe()
			cmd.Stderr = cmd.Stdout
			return cmd
		})
		if err != nil {
			return errors.New("The built-in modem could not be started: " + err.Error())
		}
		tie(cmd)
		k.mu.Lock()
		k.cmd, k.wrong = cmd, ""
		stop := k.stopped || k.rested
		k.mu.Unlock()
		if stop {
			kill(cmd)
			cmd.Wait() // or what is left of it stays until SkyHop73 stops
			return errors.New("stopped")
		}
		exited := make(chan struct{})
		gone = exited
		go func() {
			s := bufio.NewScanner(out)
			for s.Scan() {
				k.note(s.Text())
				if strings.Contains(s.Text(), "using system default") && (!k.cfg.Alone || k.cfg.hf()) {
					// The usual sound card belongs to the computer, or to
					// another radio. Never send there in place of this one.
					k.mu.Lock()
					k.wrong = "The sound card chosen for this radio could not be opened. Check that it is plugged in, and that no other program, such as Winlink, is using it."
					k.mu.Unlock()
					kill(cmd)
				}
			}
			cmd.Wait()
			close(exited)
		}()
		defer func() { kill(cmd); <-exited }()
		kissAddr, ctlAddr = "127.0.0.1:"+strconv.Itoa(kp), "127.0.0.1:"+strconv.Itoa(cp)
	} else if _, _, err := net.SplitHostPort(kissAddr); err != nil {
		kissAddr = net.JoinHostPort(kissAddr, "8001")
	}
	kiss, err := dial(kissAddr, 15*time.Second, k, gone)
	if err != nil {
		if s := k.wrongCard(); s != "" {
			return errors.New(s)
		}
		if k.cfg.Kind == "builtin" {
			return errors.New("The built-in modem did not start. " + k.lastLine())
		}
		return errors.New("Cannot reach a modem at " + kissAddr + ". Trying again.")
	}
	defer kiss.Close()
	var ctl *control
	if ctlAddr != "" {
		c, err := dial(ctlAddr, 10*time.Second, k, gone)
		if err != nil {
			return errors.New("The built-in modem did not answer. " + k.lastLine())
		}
		defer c.Close()
		ctl = newControl(c, k)
		go ctl.read()
		go ctl.poll()
	}
	k.mu.Lock()
	k.kiss, k.ctl = kiss, ctl
	stop := k.stopped || k.rested
	k.mu.Unlock()
	if stop {
		return errors.New("stopped")
	}
	if ctl != nil {
		k.set("The built-in modem (modem73) is running", true)
	} else {
		k.set("Connected to the modem at "+kissAddr, true)
	}
	k.l.Post(onUp)
	err = readKISS(kiss, func(b []byte) {
		// The modem reports a frame's signal on its control port and the
		// frame itself on this one, so either may arrive first. Each frame
		// takes its own report, and waits a moment for it if need be.
		rx := core.Rx{Data: b, SNR: 20}
		for end := time.Now().Add(250 * time.Millisecond); ctl != nil; time.Sleep(5 * time.Millisecond) {
			k.mu.Lock()
			h, fresh := k.heard, k.heardN != k.usedN
			if fresh {
				k.usedN = k.heardN
			}
			k.mu.Unlock()
			if fresh {
				rx.SNR, rx.Wide, rx.Six = h.snr, h.ofdm && fastMode(h.oper), h.six
				break
			}
			if time.Now().After(end) {
				if time.Since(h.at) < 5*time.Minute {
					rx.SNR = h.snr // no report came: the last reading is nearer the truth than a guess
				}
				break
			}
		}
		k.l.Post(func() {
			if k.rx != nil {
				k.rx(rx)
			}
		})
	})
	if s := k.wrongCard(); s != "" {
		return errors.New(s)
	}
	if k.cfg.Kind == "builtin" {
		return errors.New("The built-in modem stopped. " + k.lastLine() + " Starting it again.")
	}
	return errors.New("Lost the modem at " + kissAddr + ". Trying again.")
}

func (k *Link) wrongCard() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.wrong
}

// found is the configuration with each interface called what it is called now.
func (k *Link) found() (Config, error) {
	k.mu.Lock()
	c := k.cfg
	k.mu.Unlock()
	var err error
	if c.Audio == "" {
		for _, v := range []struct {
			id *string
			at string
		}{{&c.In, c.InAt}, {&c.Out, c.OutAt}} {
			if v.at == "" {
				continue
			}
			if *v.id, err = cardNow(v.at); err != nil {
				return c, err
			}
		}
	}
	if c.PTT == "cm108" {
		c.Chip, err = chipNow(c.chip())
	}
	return c, err
}

func (k *Link) lastLine() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := len(k.lines) - 1; i >= 0; i-- {
		s := k.lines[i]
		low := strings.ToLower(s)
		if strings.HasPrefix(s, "ALSA lib") {
			continue // the sound system's own chatter
		}
		said := "It said: " + strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "(!)"), "error")) + "."
		switch {
		case strings.Contains(low, "audio") && (strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "unhealthy")):
			return "It could not open the sound card. Check the two sound card choices, and that no other program, such as Winlink or VARA, is using the interface. " + said
		case strings.Contains(low, "cm108") && (strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "not found") || strings.Contains(low, "no ")):
			return "It could not find the keying interface on the sound card. Check that it is plugged in. " + said
		case strings.Contains(low, "serial") || strings.Contains(low, "com port"):
			return "It could not open the serial port that keys the radio. Another program may be using it. " + said
		case strings.Contains(s, "(!)") || strings.Contains(low, "error") || strings.Contains(low, "fail"):
			return said
		}
	}
	if len(k.lines) > 0 {
		return "It said: " + k.lines[len(k.lines)-1]
	}
	return ""
}

// args is the command line for modem73. The KISS and control ports listen on
// this computer only. modem73's own channel timing is off because the mesh
// already takes turns; two layers of waiting would only make acknowledgements late.
func (k *Link) args(kissPort, ctlPort int) []string { return k.cfg.args(kissPort, ctlPort) }

func (c Config) args(kissPort, ctlPort int) []string {
	a := []string{"--headless", "--config", os.DevNull, "-p", strconv.Itoa(kissPort), "--bind", "127.0.0.1",
		"--control-port", strconv.Itoa(ctlPort), "--control-bind", "127.0.0.1",
		"-m", "QPSK", "-r", "1/2", "--short", "--no-frag", "--no-csma", "--no-probe-reply",
		"--tx-delay", strconv.Itoa(c.TxDelay), "--tx-level", strconv.Itoa(c.TxLevel)}
	// Where in the audio the signal sits. See modem/build.sh. From 0.3.17 the
	// usual place is 2400 Hz: on the first two radios tried, audio around
	// 1500 Hz came through 6 dB weaker one way than audio around 2400.
	if ctr := c.center(); ctr != 1500 {
		a = append(a, "--freq", strconv.Itoa(ctr))
	}
	if c.hf() {
		a = append(a, "--modem", "robust", "--robust-mode", "RDM-600", "--no-ofdm-rx", "--no-mfsk-rx")
	}
	if call := modemCall(c.Call); call != "" {
		a = append(a, "-c", call)
	}
	if c.Audio != "" {
		a = append(a, "-d", c.Audio)
	} else {
		a = append(a, "--input-device", c.In, "--output-device", c.Out)
	}
	switch c.PTT {
	case "cm108":
		a = append(a, "--ptt", "cm108", "--cm108-gpio", strconv.Itoa(c.Gpio))
		if c.Chip != "" {
			a = append(a, "--cm108-device", c.Chip)
		}
	case "cat":
		a = append(a, "--ptt", "rigctl", "--rigctl", c.Addr)
	case "com":
		a = append(a, "--ptt", "com", "--com-port", c.ComPort, "--com-line", c.ComLine)
	case "vox":
		a = append(a, "--ptt", "vox", "--vox-lead", strconv.Itoa(int(c.voxLead()/time.Millisecond)), "--vox-tail", strconv.Itoa(int(c.voxTail()/time.Millisecond)))
	default:
		a = append(a, "--ptt", "none")
	}
	return a
}

// modemCall fits a callsign to what modem73 accepts on every kind of
// computer: up to nine letters, digits and "/". The Windows modem73 refuses
// a dash, so a suffix is written with a stroke: KE7ADD-4 goes in modem73's
// header as KE7ADD/4. Meshmail's own frames still carry KE7ADD-4.
func modemCall(s string) string {
	s = strings.ReplaceAll(s, "-", "/")
	if len(s) == 0 || len(s) > 9 {
		return ""
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c == '/') {
			return ""
		}
	}
	return s
}

func freePorts() (int, int, error) {
	var p [2]int
	for i := range p {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, 0, err
		}
		defer ln.Close()
		p[i] = ln.Addr().(*net.TCPAddr).Port
	}
	return p[0], p[1], nil
}

func dial(addr string, wait time.Duration, k *Link, gone chan struct{}) (net.Conn, error) {
	var err error
	for end := time.Now().Add(wait); ; {
		var c net.Conn
		if c, err = net.DialTimeout("tcp", addr, 2*time.Second); err == nil {
			return c, nil
		}
		k.mu.Lock()
		stop := k.stopped
		k.mu.Unlock()
		if stop || time.Now().After(end) {
			return nil, err
		}
		select {
		case <-gone: // a nil channel never fires, so this is only for a modem we started
			return nil, err
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func kill(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
	}
}

// ---- KISS ----

const (
	fend  = 0xC0
	fesc  = 0xDB
	tfend = 0xDC
	tfesc = 0xDD
)

func kissFrame(data []byte) []byte {
	b := []byte{fend, 0}
	for _, c := range data {
		switch c {
		case fend:
			b = append(b, fesc, tfend)
		case fesc:
			b = append(b, fesc, tfesc)
		default:
			b = append(b, c)
		}
	}
	return append(b, fend)
}

// readKISS calls f with each data frame from port 0 until the connection ends.
func readKISS(c io.Reader, f func([]byte)) error {
	r := bufio.NewReader(c)
	var cur []byte
	in, esc := false, false
	for {
		b, err := r.ReadByte()
		if err != nil {
			return err
		}
		switch {
		case b == fend:
			if in && len(cur) > 1 && cur[0]&0x0F == 0 {
				f(append([]byte(nil), cur[1:]...))
			}
			in, esc, cur = true, false, cur[:0]
		case !in:
		case esc:
			esc = false
			if b == tfend {
				b = fend
			} else if b == tfesc {
				b = fesc
			}
			cur = append(cur, b)
		case b == fesc:
			esc = true
		default:
			if len(cur) < 8192 {
				cur = append(cur, b)
			}
		}
	}
}

// ---- modem73's control port: a 4-byte length, then JSON ----

type control struct {
	c    net.Conn
	k    *Link
	wmu  sync.Mutex // one request at a time
	resp chan map[string]any
	dead chan struct{}
}

func newControl(c net.Conn, k *Link) *control {
	return &control{c: c, k: k, resp: make(chan map[string]any, 4), dead: make(chan struct{})}
}

func (c *control) read() {
	defer close(c.dead)
	for {
		var n [4]byte
		if _, err := io.ReadFull(c.c, n[:]); err != nil {
			return
		}
		size := binary.BigEndian.Uint32(n[:])
		if size > 1<<20 {
			return
		}
		b := make([]byte, size)
		if _, err := io.ReadFull(c.c, b); err != nil {
			return
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if ev, _ := m["event"].(string); ev != "" {
			if ev == "rx_frame" {
				h := rxInfo{at: time.Now(), ofdm: m["modem"] == "ofdm"}
				if name, _ := m["mode"].(string); strings.HasSuffix(name, " wide") {
					h.six = true // see modem/wide_apply.py
				}
				h.snr, _ = m["snr"].(float64)
				if o, ok := m["oper_mode"].(float64); ok {
					h.oper = int(o)
				}
				lv, _ := m["level_db"].(float64)
				c.k.mu.Lock()
				c.k.heard, c.k.level = h, lv
				c.k.heardN++
				if c.k.carrier.After(h.at.Add(frameOver)) {
					c.k.carrier = h.at.Add(frameOver) // the frame that was arriving is in
				}
				c.k.mu.Unlock()
			}
			continue
		}
		select {
		case c.resp <- m:
		default:
		}
	}
}

func (c *control) ask(q map[string]any) map[string]any {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	for len(c.resp) > 0 {
		<-c.resp
	}
	b, _ := json.Marshal(q)
	msg := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	c.c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.c.Write(append(msg, b...)); err != nil {
		return nil
	}
	select {
	case m := <-c.resp:
		return m
	case <-c.dead:
	case <-time.After(3 * time.Second):
	}
	return nil
}

func (c *control) tx(data []byte, oper int) bool {
	m := c.ask(map[string]any{"cmd": "tx", "data": base64.StdEncoding.EncodeToString(data), "oper_mode": oper})
	ok, _ := m["ok"].(bool)
	return ok
}

// drive sets the transmit audio level while the modem runs.
func (c *control) drive(pct int) bool {
	m := c.ask(map[string]any{"cmd": "set_config", "tx_drive": float64(pct) / 100})
	ok, _ := m["ok"].(bool)
	return ok
}

// longestFrame is how long after its sync the longest frame in use is still
// arriving: 8PSK 2/3 normal, 22 symbols. frameOver is the pause left after a
// frame ends before the channel counts as free.
const (
	longestFrame = 3600 * time.Millisecond
	frameOver    = 80 * time.Millisecond
)

type chState struct {
	state string
	ptt   bool
	queue int
	audio bool
	syncs int // frames whose start the modem has locked on to
	errs  int // and how many of those then failed
	live  bool
	level float64
	quiet int
	rx    bool // the modem's decoder is inside a frame
	hiss  float64
}

func (c *control) state() (chState, bool) {
	m := c.ask(map[string]any{"cmd": "get_status"})
	if m == nil {
		return chState{}, false
	}
	var s chState
	s.state, _ = m["channel_state"].(string)
	s.ptt, _ = m["ptt_on"].(bool)
	q, _ := m["tx_queue"].(float64)
	s.queue = int(q)
	n, _ := m["sync_count"].(float64)
	e, _ := m["rx_error_count"].(float64)
	s.syncs, s.errs = int(n), int(e)
	s.audio = true
	if a, ok := m["audio_connected"].(bool); ok {
		s.audio = a
	}
	s.rx, _ = m["mm_rx"].(bool)
	s.hiss, _ = m["mm_hiss_db"].(float64)
	if q, ok := m["mm_quiet_ms"].(float64); ok {
		s.live, s.quiet = true, int(q)
		s.level, _ = m["mm_level_db"].(float64)
		if t, _ := m["mm_tone_ms"].(float64); t > 0 {
			s.quiet = 0 // a tone is being heard, which keys up a VOX station
		}
	}
	return s, true
}

// poll keeps the channel state fresh for Busy.
//
// modem73's "rx" state is no sign that a frame is arriving: it is a
// one-second pause after a frame has been decoded. What does show a frame
// arriving is the count of syncs going up, about a second before the frame
// is complete. So the channel is taken as carrying a frame from a sync until
// that frame is decoded or fails, or a frame's longest time has passed.
func (c *control) poll() {
	syncs, errs, first := 0, 0, true
	for {
		select {
		case <-c.dead:
			return
		case <-time.After(60 * time.Millisecond):
		}
		if s, ok := c.state(); ok {
			c.k.mu.Lock()
			c.k.chBusy, c.k.ptt = s.state != "idle" || s.queue > 0, s.ptt || s.state == "tx"
			now := time.Now()
			if !first && s.syncs > syncs && !c.k.ptt {
				c.k.carrier = now.Add(c.k.longest())
			}
			if !first && s.errs > errs && c.k.carrier.After(now.Add(frameOver)) {
				c.k.carrier = now.Add(frameOver)
			}
			syncs, errs, first = s.syncs, s.errs, false
			c.k.rxNow = s.rx && !c.k.ptt
			if !c.k.cfg.Wide6 && !c.k.cfg.hf() { // the wide layout has signal where the hiss is measured, and an HF receiver never goes quiet
				c.k.hiss.hear(now, s.hiss, c.k.rxNow, c.k.ptt)
				c.k.hissNow = s.hiss
			}
			c.k.live, c.k.liveLevel, c.k.quiet = s.live, s.level, s.quiet
			if !s.live || s.quiet >= 250 || c.k.ptt {
				c.k.loudSince, c.k.stuck = time.Time{}, false
			} else if c.k.loudSince.IsZero() {
				c.k.loudSince = now
			} else if now.Sub(c.k.loudSince) > 20*time.Second {
				c.k.stuck = true
			}
			if c.k.ctl == c && !c.k.stopped {
				if s.audio {
					c.k.status, c.k.ok = "The built-in modem (modem73) is running", true
				} else {
					c.k.status, c.k.ok = "The built-in modem is running, but it has lost the sound card. Check that the interface is plugged in.", false
				}
			}
			c.k.mu.Unlock()
		}
	}
}

// waitSent returns once a queued frame has gone out: the modem was seen
// transmitting and then stopped. If it never starts, the frame is given up.
func (c *control) waitSent(limit time.Duration) bool {
	end := time.Now().Add(limit)
	started := false
	for time.Now().Before(end) {
		s, ok := c.state()
		if !ok {
			return false
		}
		active := s.state == "tx" || s.ptt || s.queue > 0
		if active {
			started = true
		} else if started {
			return true
		} else if time.Until(end) < limit-3*time.Second {
			return false // it never keyed
		}
		select {
		case <-c.dead:
			return false
		case <-time.After(40 * time.Millisecond):
		}
	}
	return started
}
