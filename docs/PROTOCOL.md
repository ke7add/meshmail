# Who uses what on the air

Numbers that two pieces of work must not both take. Add a line here before
using one. A number that has been in a release keeps its meaning for good.
The signed text begins with `meshmail` and must stay so: changing it would
make stations refuse each other.

## Frame types (low 6 bits of the type byte, `core/frame.go`)

`0x80` in that byte means signed and `0x40` means "not acknowledged, more
follows", so a type must be below 64.

| Type | Name | Use | State |
|---|---|---|---|
| 1-11 | THello to TProbe | see `core/frame.go` | released |
| 12 | TPos | position report, always signed | positions and iGate, from 0.3.23 |
| 13 | TBoard | questions to a bulletin board, and its short answers | bulletin board, from 0.3.24 |
| 14 | TChat | live chat to everyone, always signed, passed on by clouds | keyboard chat, from 0.3.26 |
| 15-63 | - | | free |

After 0.3.27 chat may leave in one transmission with mail, just ahead of a
piece or of an answer. It is then marked `0x40` like a piece of a run.

A new type that is not urgent must wait while mail is moving (`mailMoving`
in `core/link.go`), both before it is queued and in the queue.

## Capability bits (second byte of the hello, `core/node.go`)

| Bit | Name | State |
|---|---|---|
| 1, 2, 4, 8, 16, 32 | capWide, capMailbox, capAsk, capShort, capBurst, capWide6 | released |
| 64 | capResend | a piece sent again acknowledges the list that asked for it, and what arrived in an earlier cut is kept; from 0.3.23 |
| 128 | capMore | more bytes follow; read by this version, not yet sent by any |

**All eight are taken.** For more, with `capMore` set, the byte after "hang" is a length
and that many bytes follow it, before the key and signature and covered by
them. The first is to be a second capability byte. Stations up to 0.3.22
refuse a signed hello with anything extra in it, so nobody may send this until
every station reads it. Use a bit only when the sender must know beforehand:
a new frame type needs none if older stations can simply ignore it.

## Mail kinds (`core/mail.go`)

| Kind | Use | State |
|---|---|---|
| 0, 1, 2 | mail, receipt, bounce | released |
| 3 | bulletin; Ref holds the thread (byte 0) and days to keep it (byte 1) | bulletin board, from 0.3.24 |
| 4 | list of titles, from a cloud to a station that asked; the body is not text | bulletin board, from 0.3.24 |
| 5 | an author takes back bulletin Ref | bulletin board, from 0.3.24 |

Attached files are text blocks in an ordinary message and use no number.

Messages to and from APRS are ordinary mail (kind 0) too, from 0.3.28. They use
no number. Their first line says what they are, and older versions show it:

| First line | From | Meaning |
|---|---|---|
| `@aprs KE7ADD-4` | a station, to an iGate | pass the rest on to KE7ADD-4 on APRS |
| `@from aprs KE7ADD-4 01` | an iGate, to a station | KE7ADD-4 on APRS wrote the rest, and numbered it 01. The signature is the iGate's |
| `@status aprs confirmed 0123456789abcdef` | an iGate, to a station | that message of yours was confirmed; or `failed`, with the reason in the rest |

The message number (ID) of `@from` mail is made from what it says, so two iGates
give it the same one and every version takes it once: the first 8 bytes of the
SHA-256 of `from aprs`, the sender, the addressee, the sender's number up to a
`}`, the text and the day (Unix time / 86400; without a number, / 300), with a
line feed between them. The `aprs` may become the name of another network later.

## Inside other payloads

| Where | Taken | Free |
|---|---|---|
| TStatus codes | 0-5 | 6-255 |
| TAck | the frame's number (4 bytes), how well it was heard (1), the same for the wide layout (1); after 0.3.27 a byte of flags: 1 "takes chat ahead of an answer"; after 0.3.28: 8 "lines of chat that have come follow": count, then each a station (7) and the number of its line (4) | flags 2 and 4 are spoken for, 16-128 |
| TUnreach reasons | 1-5 | 6-255 |
| TBoard first byte | 1-5 | 6-255 |
| Bulletin thread | 1-5; 0 is kept for a thread shared by all clouds | |
| TPos format | 1 | |
| TChat first byte | 1 a line: number (4 bytes), count of receipts, each a station (7) and the number of its line (4), then text; 2 receipts alone: count, then the same; 3 "I am here", with flag 1 to ask who else is and, after 0.3.28, flag 2 "reads in acknowledgements which lines have come"; 4 "I have left" | 5-255 |
| TChat second byte | low half: room, 0; high half: the hop limit it set out with | rooms 1-15 |
| TPos flags | 1 "for the mesh only"; from 0.3.25: 2 speed in 1/10 m/s and course in degrees follow the comment, 4 height in metres follows them, two bytes each | 8, 16, 32, 64, 128 |
| modem73 `tx` flags | `0x1000` wide, `0x2000` another frame follows, `0x4000` alone: the data is Morse to sound, as dots, dashes and spaces | |

## Reading the sender's callsign

Nothing SkyHop73 sends is encrypted, and every transmission says who sends it,
twice: once in the modem's own header and once inside the frame. This is how
to read both. The modem is [modem73](https://github.com/RFnexus/modem73),
public domain, and its source is the full description of the signal.

### In modem73's header

Each OFDM frame starts with a header symbol of 56 bits, with a 16-bit check
after them. The program reads it as one number:

- the lowest 8 bits are the mode (modulation, code rate and length),
- the other 48 bits are the callsign.

Divide the callsign number by 40 again and again. Each remainder is one
character, **the last one first**, from this row, counting from 0:

    (space) - (not used) / 0 1 2 3 4 5 6 7 8 9 A B C ... Z

So 3 is `/`, 4 is `0`, 13 is `9`, 14 is `A` and 39 is `Z`. The station number comes after
a stroke here, not a dash, because the Windows modem refuses a dash: KE7ADD-4
is `KE7ADD/4`.

### In the frame

The bytes the modem hands over (also on its KISS port) begin like this:

| Byte | What |
|---|---|
| 0 | 1, the version of the format |
| 1 | the type of frame, see above |
| 2 | how many more times it may be sent on |
| 3-9 | **the station transmitting now** |
| 10-16 | the station it is for, or all `FF` for everyone |
| 17-23 | the station that wrote it first |
| 24-30 | the station it is meant for in the end |
| 31-34 | a number that tells frames apart |
| 35-36 | the length of what follows |
| then | the contents, and a CRC-32 of everything before it |

A callsign takes 7 bytes. The first 6 are one number, most significant byte
first. Divide it by 40 again and again until nothing is left. Each remainder is
one character, **the first one first**, from this row, counting from 0:

    (space) A B C ... Z 0 1 2 3 4 5 6 7 8 9 / .

So 1 is `A`, 26 is `Z`, 27 is `0` and 36 is `9`. The seventh byte is the
station number, 0 to 15; 0 means there is none.

**Example.** `00 00 19 08 0F 53 04`. The first six bytes are the number
419958611. Its remainders are 11, 5, 34, 1, 4, 4, which are K, E, 7, A, D, D.
The last byte is 4. The station is KE7ADD-4.

### In Morse

An owner can have the callsign sent in Morse as well ("CW ID" on the Radio
page). It is off unless switched on.
