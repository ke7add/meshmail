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
| 12 | TPos | position report, always signed | positions and iGate, not yet released |
| 13 | TBoard | questions to a bulletin board, and its short answers | bulletin board, not yet released |
| 14-63 | - | | free |

A new type that is not urgent must wait while mail is moving (`mailMoving`
in `core/link.go`), both before it is queued and in the queue.

## Capability bits (second byte of the hello, `core/node.go`)

| Bit | Name | State |
|---|---|---|
| 1, 2, 4, 8, 16, 32 | capWide, capMailbox, capAsk, capShort, capBurst, capWide6 | released |
| 64 | capResend | a piece sent again acknowledges the list that asked for it, and what arrived in an earlier cut is kept; not yet released |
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
| 3 | bulletin; Ref holds the thread (byte 0) and days to keep it (byte 1) | bulletin board, not yet released |
| 4 | list of titles, from a cloud to a station that asked; the body is not text | bulletin board, not yet released |
| 5 | an author takes back bulletin Ref | bulletin board, not yet released |

Attached files are text blocks in an ordinary message and use no number.

## Inside other payloads

| Where | Taken | Free |
|---|---|---|
| TStatus codes | 0-5 | 6-255 |
| TUnreach reasons | 1-5 | 6-255 |
| TBoard first byte | 1-5 | 6-255 |
| Bulletin thread | 1-5; 0 is kept for a thread shared by all clouds | |
| TPos format | 1 | |
| TPos flags | 1 "for the mesh only" | 2, 4, 8, 16, 32, 64, 128 |
| modem73 `tx` flags | `0x1000` wide, `0x2000` another frame follows, `0x4000` alone: the data is Morse to sound, as dots, dashes and spaces | |
