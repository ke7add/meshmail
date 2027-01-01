package radio

import (
	"strings"
	"time"
)

var morse = map[rune]string{
	'A': ".-", 'B': "-...", 'C': "-.-.", 'D': "-..", 'E': ".", 'F': "..-.", 'G': "--.",
	'H': "....", 'I': "..", 'J': ".---", 'K': "-.-", 'L': ".-..", 'M': "--", 'N': "-.",
	'O': "---", 'P': ".--.", 'Q': "--.-", 'R': ".-.", 'S': "...", 'T': "-", 'U': "..-",
	'V': "...-", 'W': ".--", 'X': "-..-", 'Y': "-.--", 'Z': "--..",
	'0': "-----", '1': ".----", '2': "..---", '3': "...--", '4': "....-",
	'5': ".....", '6': "-....", '7': "--...", '8': "---..", '9': "----.",
}

// morseUnit is the length of a dot: 19.2 words a minute. FCC rule 97.119
// allows an automatic identification in Morse no more than 20. The modem
// keeps the same figure (modem/wide_apply.py).
const morseUnit = time.Second / 16

// idMorse is a callsign in dots and dashes, a space between characters. The
// station number is left out: KE7ADD-4 is identified by the licensed KE7ADD.
func idMorse(call string) string {
	call, _, _ = strings.Cut(strings.ToUpper(call), "-")
	var out []string
	for _, c := range call {
		m, ok := morse[c]
		if !ok {
			return ""
		}
		out = append(out, m)
	}
	return strings.Join(out, " ")
}

// morseTime is how long the modem takes to sound it, with the pause of three
// dots it leaves at each end.
func morseTime(s string) time.Duration {
	units := 3 + 2
	for _, c := range s {
		switch c {
		case '.':
			units += 2
		case '-':
			units += 4
		default:
			units += 2
		}
	}
	return time.Duration(units) * morseUnit
}

// HasID says whether the owner wants the callsign sent in Morse, and this
// modem can.
func (k *Link) HasID() bool {
	return k.cfg.CWID && k.cfg.Kind == "builtin" && idMorse(k.cfg.Call) != ""
}

func (k *Link) idMode() mode {
	s := idMorse(k.cfg.Call)
	return mode{name: "Morse", oper: 0x4000, room: len(s), fixed: morseTime(s)}
}

// IDAirtime is how long that holds the channel.
func (k *Link) IDAirtime() time.Duration { return k.onAir(k.idMode()) }

// SendID sends the callsign in Morse. core/ident.go decides when.
func (k *Link) SendID(done func()) {
	m := k.idMode()
	k.stepped = &m
	k.Send([]byte(idMorse(k.cfg.Call)), false, done)
}
