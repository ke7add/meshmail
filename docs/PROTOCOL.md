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
| 15 | TTurn | whose mail goes next, or a question for a turn; to everyone, one hop | turns for mail, from 0.3.29 |
| 16 | TGroup | one mail message for several stations, and their answers; one hop | messages to several, from 0.3.30 |
| 17-63 | - | | free |

From 0.3.28 chat may leave in one transmission with mail, just ahead of a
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
| 6 | receipts that a cloud has gathered for one message to several stations | messages to several, from 0.3.30 |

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
| TAck | the frame's number (4 bytes), how well it was heard (1), the same for the wide layout (1); from 0.3.28 a byte of flags: 1 "takes chat ahead of an answer"; from 0.3.29: 2 "reads squeezed mail"; 4 "reads turns for mail", 16 "does not hear everyone" (see "Turns for mail"), 8 "lines of chat that have come follow": count, then each a station (7) and the number of its line (4); from 0.3.30: 32 "reads the brief header", 64 "reads squeezed mail by the second method too", 128 "a second byte of flags follows", after the lines of chat and before a word about turns: 1 "reads one message for several stations" | second byte: 2, 4, 8, 16, 32, 64, 128 |
| TUnreach reasons | 1-5 | 6-255 |
| TBoard first byte | 1-5 | 6-255 |
| TBoard question (first byte 1 or 2), after the number | from 0.3.30: a byte of flags: 1 "the answer may come in place of the acknowledgement, under the question's frame number with every bit turned over"; then how well the asker hears the cloud, as in a TAck, 0 if not lately. Older clouds read past both | flags 2-128 |
| Bulletin thread | 1-5; 0 is kept for a thread shared by all clouds | |
| TPos format | 1 | |
| TChat first byte | 1 a line: number (4 bytes), count of receipts, each a station (7) and the number of its line (4), then text; 2 receipts alone: count, then the same; 3 "I am here", with flag 1 to ask who else is; 4 "I have left"; from 0.3.28: 5 several lines in one frame, with turns (see "A busy chat") | 6-255 |
| TChat second byte | low half: room, 0; high half: the hop limit it set out with | rooms 1-15 |
| TChat "I am here" flags | 1 who else is?; from 0.3.28: 2 reads kind 5; from 0.3.29: 4 reads in acknowledgements which lines have come, and another byte follows: how well it hears the others; from 0.3.30: 8 reads the brief header; from 0.3.32: 16 a cloud that is about to call the roll, so nobody need answer | 32, 64, 128 |
| TChat receipts alone, byte after the receipts | from 0.3.28: 1 reads kind 5; from 0.3.29 another byte follows: how well it hears the others (see "How quick a line goes"); from 0.3.30: 4 reads the brief header, 8 the lines have come, but nobody has had the page open for ten minutes (said only when one other is in the chat); from 0.3.32: 16 speaks in a turn for anyone, 32 has more to say | 2, 64, 128 |
| TChat line number in a receipt | up to `0xFDFFFFFF` a line; from 0.3.28: top byte `0xFF` the packs held, `0xFE` what the sender is (see "A busy chat") | |
| TPos flags | 1 "for the mesh only"; from 0.3.25: 2 speed in 1/10 m/s and course in degrees follow the comment, 4 height in metres follows them, two bytes each | 8, 16, 32, 64, 128 |
| modem73 `tx` flags | `0x1000` wide, `0x2000` another frame follows, `0x4000` alone: the data is Morse to sound, as dots, dashes and spaces | |

## A busy chat

From 0.3.28 several lines go in one frame, and one station hands out turns. A
frame of kind 5 is a TChat frame to everyone with a hop limit of 1 and without
a signature of its own. Each line in it is signed by the station that wrote it,
exactly as if it had come alone, and is checked the same way. Numbers are big
end first.

| Bytes | What |
|---|---|
| 1 | 5 |
| 1 | `0x10` |
| 1 | flags: 1 turns follow; 2 the turns only say who has what, and nobody is to answer; from 0.3.32: 4 the sender is a cloud that shares the channel with others (see "Several clouds") |
| 4, if flag 1 | number of this pack, which comes round after 255; length of a long and of a short turn in 1/10 s; count of turns |
| 10 for each turn | station (7), from 0.3.32 all zeros for anyone; 1 for a long turn, 0 for a short one; which of the 16 packs before this one it is known to have (2), lowest bit for the newest |
| 14 and more for each line | station that wrote it (7), frame ID (4), hop limit (1), length of what follows (2), then the signed contents of its TChat frame |

A line of length 0 is only named: all should have heard it, and one that has
not says so by leaving the pack out of its receipt. Receipts alone (kind 2) can
stand in a pack too.

From 0.3.30 a hop limit of 1 in a line of length 0 means that its writer signs
with a key other than the one the leader has on file. The leader says so that
it has the line, and never sends it in full. A station that has missed it leaves
the pack out of its receipt only if it hears the writer. The writer then sends
the line again itself, three times in all at most.

**Turns.** They follow one another from the end of the pack, 50 ms after it. A
station starts only within its own turn and when the channel is clear. In a
short turn it sends its receipt, or a line that it has just been given. The
leader goes again after the last turn. When nothing has come from it 2.5 s
after that, anyone may speak. In a pack with no turns and without flag 2, another
pack follows at once.

**Who leads.** A cloud before others, then by callsign, each 4 s after the one
before, or 1.5 s if it has led within the last 3 minutes. A station leads only when it can hear everyone it chats with, and one
that is not a cloud leads beside its cloud only when that one led before and has
twice left a line unanswered. It gives the lead up to one that comes before it. After two
rounds in which nobody at all answered it stops, and begins again 1 to 9 s later.

**One at a time.** Turns make people wait, so they are given only when lines meet:
for 45 s after one had to be sent again, while someone has more to say, or when
more than one line waits. Otherwise the leader sends a pack with flag 2, within a second
of each line, which says that it has it. Anyone may speak after that. A station
that misses a line named there, or the pack before, says so within about a
second and the leader sends the line in full. With up to three others in the
chat, or five when everyone hears everyone, the rest give their receipts once
nobody has said anything for 9 s, in order of callsign, 2.1 s apart. Where not
all hear each other they wait, and with up to three others the leader gives one
round of turns for them after 12 s. A pack with no line in it needs no receipt. If
the leader wrote the line itself and nobody has spoken or given a receipt 13 s
after the pack, it sends the line again.

From 0.3.32 the leader also asks when the rest give their receipts by
themselves and one of them has said nothing 3 s after the last of them was due:
it sends the line again with a round of turns. That one was sending itself when
the line came, most likely, and does not know of it.

**A turn for anyone** (from 0.3.32). Where not all hear each other, the leader
cannot know who else is there, and they would run into each other. So for 5
minutes after someone has come, and when it has heard something garbled, a round
has a turn whose station is all zeros. Whoever has no turn of its own and has
something to say may take it. Older versions pass over it. At most two give
their receipts in one round there, and those who lack something come first.

A cloud that has just started, or hears someone new, calls the roll: a pack with
short turns for anyone. Each that it does not know takes one of them by chance
and sends its receipts alone. The two bytes of such a turn, which would say what
packs a station has, hold a short form of the call of one that it knows already
and that need not answer. It does so six times at most.

**Several clouds** (from 0.3.32). A cloud sets flag 4 in its packs. One that
hears another do so leads only the stations that it hears itself and that have
not chosen the other, and it leads although it cannot hear everybody. At the end
of each round it gives the other cloud three long turns. To its own stations
these are like any others, so they keep still. The other cloud sends its own
pack in the first of them, and begins its round so. With nothing to send it
says so with flags 2 and 4. With no word from it within those turns the first
goes on, and the one whose callsign comes later waits 4.2 s more, so that they
do not go on at the same moments. A line that a cloud has passed on and that two
packs of the other do not hold goes again. A cloud that gets a line for the
second time from the other only names it, with a hop limit of 1 and a length of 0.
Lines set out with a hop limit of 3, so that they get past two clouds.

**Receipts to the leader.** They take the form of the others, a station and four
bytes. With the leader's call, `0xFF`, the number of its last pack, and two bytes
for that one and the 15 before, lowest bit for the newest. With the sender's own
call, `0xFE`, then flags, 1 it has more to say, 2 it hears everyone itself, 4 this line
has gone before and 8 it speaks in a turn for anyone (from 0.3.32),
then a byte on how well it hears the others (from 0.3.29, 0 before; see "How
quick a line goes") and one for how many others it chats with. Versions before 0.3.28 take
them for lines they do not know and leave them alone.

**Beside older versions.** A station shows that it reads kind 5 by flag 2 of "I
am here", by the byte after receipts alone, and by the `0xFE` receipt in a line.
While anyone in the chat has sent one of these without it, no pack is sent and
all goes as in 0.3.26. A few words that fit the short frame only without the
`0xFE` receipt go without it if the station has said the same within ten minutes,
and say nothing about which version it is. The same holds on HF and for a station that chats on more
than one radio.

The turns and who has what are not signed, as the link's acknowledgements are
not. A forged one can waste time or show a wrong "got by", but it cannot put a
word in anyone's mouth.

**A new key.** A station that was set up again signs with a new key. Until the
operator accepts it, lines under it are shown and marked, and nobody passes them
on. From 0.3.30 its receipts, and what it says there of how well it hears, count
in the chat for one thing: whether and how a line goes again. Each has to fit the
new key that the station showed in a call or an earlier frame, and a stamp that
only goes up. They do not count within 3 minutes of hearing the key on file, or
within 30 minutes once both keys, or two new ones, have been heard. A call to one
station that asks for its signature is answered even if it comes under a new key.

Where just two are in the chat and hear each other, nobody leads. From 0.3.29
each of them answers a frame of chat a quarter of a second after it ends, with
its own waiting lines in one frame if it has any and with receipts alone if it
has not. Whoever has sent a line sends no other until that answer has come. If
none has begun 2.6 s after the line, the two have most likely started at the
same moment. Then one sends again at once and the other 3 s later, and the next
time the other way round, so that they do not meet again. A cloud that is one of
the two gives a receipt instead of passing the line on. Nothing in the frames is
new, and a station of an older version is written to in the old way.

Beside mail between two stations nobody hands out turns. While lines come thick
and fast, or one has just been sent again, those who wait each have their own
moment to start: 1.6 s apart, counted from when the last transmission ended. The
number of the last frame heard says who is first. Each callsign's seven bytes
give a CRC-32; that times (twice the number plus 1), in 32 bits, without its
lowest 8 bits, puts them in order, the smallest first. The two who exchange the
mail are left out. Those who start mail or have had no answer to it wait until
two could have started. Several waiting lines of one station go in one frame of
kind 5. An acknowledgement of mail names the chat lines that have come, and a
line that the next one does not name goes again, up to five times in all.

## How quick a line goes

From 0.3.29 a frame of chat of 127 to 254 bytes may go in 16-QAM 1/2 short and
one of up to 339 in 16-QAM 2/3 short, which take 1.1 s where the sturdy mode
takes 2.7. Every version reads both, and the sender alone chooses. It does so only
while the signal is good at every station that should read the frame: 15 dB for the
first and 18 for the second, by that station's own account from the last 15 minutes.

- That account is the one in acknowledgements, or a byte in receipts alone, in "I am
  here" and in the `0xFE` receipt of a line: the worst signal among the others in
  the chat and the sender's cloud, in whole dB above -21. 128 is added if it does
  not hear all of them itself, and then only its cloud goes by it. 0 is not said.
  It counts once that station has shown that it knows of the reader.
- It keeps counting while that station confirms lines that went the quick way.
  After three of those without a word from it, the sturdy mode is used.
- For the sender's own cloud, which is heard passing the line on, and beside mail,
  3 dB less than the station comes in does in place of its word.
- A station in reach that is not in the chat holds the quick modes off if it is
  known to be weak, and for three minutes after the sender has joined in any case.
- A line that goes a second time goes the sturdy way, whoever sends it. After two
  quick lines that had to go again, all do for ten minutes.
- A station that reads along says "I am here" once more if it sees receipts for
  lines it never got and has itself sent nothing for a minute.

## Questions to a bulletin board

A question (TBoard 1 or 2) is a byte saying which, the board's number (4) and a
number (4). From 0.3.30 two bytes follow: flags, and how well the asker hears the
cloud (as in a TAck; 0 is not said), so that a cloud which does not know need not
test the link before a long answer. Older clouds do not look at them.

With flag 1 the answer may go in place of the acknowledgement: the first piece of a
list or a bulletin (TData), or a short answer (TBoard 3 to 5). It is sent at once, as
an acknowledgement is, and its frame number is that of the question with all 32 bits
turned over. A cloud does so only for a question that came straight from the station
that asks, and only if nothing else waits to be sent. Otherwise it acknowledges
the question and answers when the channel is free, as before 0.3.30.

- An asker that noticed something on the channel after its question, but read nothing,
  waits about five seconds longer before it asks again. The cloud, which has no receipt,
  sends the answer again in that time.
- The same question come again while the cloud waits for the receipt means that the
  answer was not heard. The cloud sends it again, and no acknowledgement.
- Another piece of mail from the cloud, without that number, leaves the question open.
  It goes again only if that mail was not the answer.
- A question may follow the last answer without the usual 4.5 seconds of silence when
  nobody else has been heard for 15 minutes, or when the questions and answers before it
  took less than 7 seconds together.

## Squeezed mail

From 0.3.29 mail is squeezed (compressed) on its way to a station that has said it
reads it that way. English text takes a bit under half the bytes. It hides nothing:
the method is the one in every zip file, and what follows is all it takes to
read it.

The pieces of a message (TData) put together are: a count, that many stations
(7 bytes each) whose mailboxes have kept it, and then the message. A plain message begins
with `M`. A squeezed one is:

| Bytes | What |
|---|---|
| 1 | `Z` |
| 1 | 1: the method and the word list below. Another of either gets another number |
| 32 | the author's public key |
| 64 | the author's signature |
| the rest | the message without its last 96 bytes (that key and signature), as raw DEFLATE ([RFC 1951](https://www.rfc-editor.org/rfc/rfc1951)) with a preset dictionary |

Unpacked, with the key and signature put back at the end, it is the plain
message byte for byte, so the signature is checked as always. The dictionary
is the word list with each line end and run of spaces made one space, and one
space at the end: 5,143 bytes. In Python:

    import re, zlib
    words = (" ".join(open("words.txt").read().split()) + " ").encode()
    d = zlib.decompressobj(-15, zdict=words)
    plain = d.decompress(b[98:]) + b[2:98]

Mail that an iGate took from APRS (`@from aprs`) is never squeezed: relays look at
how it begins, to keep it off HF.

A station says that it reads this with flag 2 in its acknowledgements (TAck), and,
to one it does not hear directly, with the three bytes `Z`, 2, 0 after the signature of
a receipt (TStatus 1) that was not sent in place of an acknowledgement. Older versions ignore
both. Mail goes plain to a station that has not said so. If one that has said so
answers that a message was damaged, the message is sent to it again plain. Squeezing is
undone by each station that takes the message into its mailbox, so an older one further on
gets it plain. Relays pass the pieces on as they are.

A receiver must stop unpacking at 65,830 bytes, the most a message can be, and
refuse what does not end exactly where the pieces end.

The word list (`core/words.txt`). It may never change:

<!-- word list 1 -->
```
January February March April May June July August September October November December
Monday Tuesday Wednesday Thursday Friday Saturday Sunday
wilderness avalanche wildfire earthquake landslide evacuation evacuated evacuate hospital medical injured injuries
ambulance sheriff fire department police search and rescue Red Cross volunteers volunteer shelter supplies
emergency operations center incident commander situation report priority routine welfare damage assessment
power is out power outage generator batteries battery solar panel fuel propane drinking water food blankets
highway road closed bridge flooded flooding snow heavy rain wind gusts temperature degrees weather forecast
north south east west northern southern eastern western mountain valley river creek trail trailhead campground
latitude longitude elevation miles feet kilometers meters hours minutes seconds
amateur radio club license exam session Technician General Extra operator operators station stations
repeater frequency frequencies channel simplex offset tone squelch antenna antennas coax feedline tower
transceiver transmitter transmit receiver receive received receiving signal signals strength noise level
bandwidth modem packet digital mode modes sound card interface cable connector power supply watts volts
Winlink APRS gateway internet email mailbox bulletin message messages traffic net control check-in check-ins
software version update updated install installed settings setup computer laptop Windows Linux Raspberry Pi
https://www. http:// .com .org .net @gmail.com
----- file: bytes), base64 ----- ----- end of file -----
quick brown fox jumps over the lazy dog. 0123456789
Good morning Good afternoon Good evening Hello Hi Dear everyone Please let me know if you have any questions.
Thank you for your help. Thanks again Thank you very much Talk to you soon Best regards Sincerely
I am going to be I have been I will be there We are going to We have been We will be You can see
Is there any Are you going to Do you have Can you hear me Could you please Would you like to Let me know
Here is the This is the There is a There are It is It was It will be They are He said She said
What time When will Where is How many How much Who is Why not If you If the In the On the At the For the
meeting next week last week this week next month last night this morning this afternoon this evening tonight
tomorrow yesterday today at noon o'clock weekend
about above across after again against all almost alone along already also although always among another
answer any anyone anything around arrive arrived ask asked away back because become before began behind being
believe below best better between both bring brought build building built business but buy call called came
cannot care change changed check children city clear close cold come coming complete copy could country county
couple course day days did didn't different does doesn't doing don't done down during each early easy either else
end enough even evening ever every everyone everything example family far few field find fine first follow
following found four free friend friends from front full gave get getting give given go going gone good got great
ground group had half hand happen hard has haven't having head hear heard help her here high him his hold home
hope hour house however hundred I'll I'm I've important include including information inside instead isn't it's
just keep kind know known large last late later least leave left less let letter level life light like line list
little live local long look looking lost made mail main make making many maybe mean might mile minute miss money
more morning most move moved much must my name near need needed needs never new night nothing number numbers off
office often old once one only open order other others our out over own part parts people perhaps phone place plan
plans please point possible probably problem problems put question questions quite radio ran rather read ready
really reason remember report reported right room run running said same saw say school second see seem seen send
sending sent set several she should show side since small some someone something soon sorry still stop street such
sure system take taken talk team tell ten test testing than that that's their them then there these they thing
things think third those though thought three through time times together told too took town tried trip try trying
turn two under understand until up us use used using usually very wait waiting want wanted was wasn't water way
we week weeks well went were what when where whether which while white who whole why will wish with within without
won't work worked working world worth would write written wrong year years yes yet you young your
and it is the that was for of the in the to the on the and the to be for the at the with the from the
it was of a in a is a to a and I I have I think that the as well as one of the a lot of out of the
be able to there is there are they are you are we are I am this is which is that is will be would be has been
have been , and , but . The . This . It . We . I . If . There
```

### The second method

From 0.3.30. It takes about a third fewer bytes again. A station says that it reads it
with flag 64 next to flag 2, in its acknowledgements and in the three bytes after a receipt
(`Z`, 66, 0). A station that says only 2 gets the first method. A receipt sent in place of an acknowledgement
(TStatus 1 under the piece's own number) has the same three bytes after how well the piece was heard, but only when it goes to a
station that has said it reads this method and still sends its mail another way: older ones would misread the receipt. It hides nothing either: what follows is all it takes, and
[unsqueeze.py](unsqueeze.py) is a reader written from it that needs nothing else of SkyHop73 than the word list.

| Bytes | What |
|---|---|
| 1 | `Z` |
| 1 | 2: this method and its word list |
| 1 | the kind of mail (0-15), and flags: 16 the author's key is left out, 32 the author is the station that sends these pieces (Src of the frames), 64 it is for the station they are sent to (Dst). 128 is refused |
| 64 | the author's signature |
| 32 | the author's key, without flag 16 |
| 4 | the time |
| 7 | the author, without flag 32 |
| 7 | the addressee, without flag 64 |
| 8 | the message it is about, if the kind is not 0 |
| 1, 2 | the length in bytes of the subject and of the text |
| the rest | the subject and the text, one after the other, squeezed |

The number of the message is not in it, because every piece begins with it. The plain
message is put together again from all this, and its signature is checked as always. The key is left
out only when flag 32 is set and the receiver has acknowledged a signed hello or a message that carried it. If it
has no key on file, or another, it answers that the message was damaged and the message goes again with the key; after
that, plain.

**How the text is squeezed.** All numbers are whole, divisions drop the fraction, and `>>` rounds down.
Unsigned 32-bit numbers wrap. Text is taken bit by bit, each byte from its highest bit. For
each bit both ends work out `p`, the chance in 1/4096 that it is a 1.

- *Coder.* `lo` = 0, `hi` = 2^32-1. `mid = lo + ((hi-lo) * p >> 12)`. A 1 sets `hi = mid`, a 0 sets `lo = mid+1`. While
  the highest bytes of both are the same, that byte is sent, and `lo` takes in a byte of 0 and `hi` one of 255. At the end come the fewest
  bytes that, followed by zeros, lie from `lo` to `hi`. The reader takes a 1 where its four bytes are at most `mid`.
- *Hash.* `H(a,b)`: `h = a*0x2F0B4C47 + b*0x9E3779B1 + 0x01234567`, then `h xor (h>>15)`.
- *Squash and stretch.* `squash(x)` for x from -2047 to 2047 lies on straight lines between the 33 values
  1, 2, 3, 6, 10, 16, 27, 45, 73, 120, 194, 310, 488, 747, 1101, 1546, 2047, 2549, 2994, 3348, 3607, 3785, 3901, 3975, 4022, 4050, 4068, 4079, 4085, 4089, 4092, 4093, 4094
  at -2048, -1920, and so on by 128, with 64 added before the division by 128. `stretch(p)` is the lowest x with `squash(x) >= p`, or 2047.
- *Contexts.* After each byte, ten: 0 is always 0; 1 to 6 are `h = H(h+o, c+1)` for o from 1 to 6, starting from h = 0, where c is the o-th byte back (0 if there is none);
  7 is `H(w0, 77)`; 8 is `H(w0, w1+99)`; 9 is `H(w1, w2 + H(w0, 5))`. `w0` is the word under way: `w0 = H(w0, c)` for each letter (made small), apostrophe and byte from 128.
  Any other byte after a word moves w1 to w2 and w0 to w1 and sets w0 to 0.
- *Places.* Each context has a memory of 2^17 places with a chance (of 65536, at first 32768), a count and a check byte, both at first 0. With `c0` a 1 followed by the bits so far of this byte,
  `h = H(context + i*0x3D4D51CB, c0)`; the place is `h>>15` and the check is the low byte of h. For contexts 2 to 9, if the check is another, the place with its lowest bit turned over is tried;
  if that is another's too, the one of the two seen less often (the first if equal) is emptied and taken.
- *Opinions.* Two from each place, 0 if its count is 0: `stretch(P)` and `(P-2048) * min(count,16) / 16`, with P its chance `>>4`. Two from the repeat (below). Last, 256.
- *Repeat.* A table of 2^16 holds where each run of five bytes last ended (run `H(h,b)` over them from h = 0, `>>16`). When no repeat is held, the place found is compared backwards, to 60 bytes at most, and held if 4 or more are the same.
  It says that the next bit is the one that stood there, as long as the bits of this byte agree. `T` is its trust (at first 32768, one for each length below 16 and then for each 4 more, to 31), `>>4`: the opinions are `max(stretch(T),0)` and `T-2048`, turned negative for a 0.
  After the bit, trust gains `(65535-trust)>>6` if it was right and loses `trust>>6` if not, and then the repeat is over.
- *Weighing.* Three sets of 23 weights, at first 10000, are chosen by c0, by the last byte, and by `(L*3+R)*8 + bits so far`, where L is the highest of contexts 1 to 6 whose place has a count, and R is 0 without a repeat, 1, or 2 if it is longer than 15.
  Each gives x = the sum of weight times opinion, `>>16`, kept within 2047 either way. `p = squash((x1+x2+x3)/3)`, kept from 1 to 4095.
- *Learning.* With y the bit, each weight gains `(opinion * (y*4096 - squash(x)) * 6 + 8192) >> 14`. Each place's chance gains `(y*65535 - chance) * (655360/(10*count+13)) >> 16`, and its count goes up by one, to 60 at most.

Before a message both ends take in the word list `core/words2.txt` in the same way, without coding it. It is 39,284 bytes long and may never change. Its SHA-256 is
`e0c0366d41db4f33645b1603be6b3108eb4fcfa9414fd582422cd38f9c98192a`. It holds the words of the first list, sentences of the kind hams send, and phrases that at least eight
different people used on public mailing lists.

A receiver refuses a text longer than 64 times its squeezed bytes and 64 more, so that a short frame from a stranger can not keep it busy. A sender uses the first method for such a message, and wherever that is shorter.

## Turns for mail

From 0.3.29 a cloud can hand out turns for mail, when stations around it do not
hear each other, or when people chat while mail moves. Nothing is sent about
turns on a quiet channel, or where everyone hears everyone and nobody chats, or
on HF, or by a cloud that hears another cloud on the same channel.

**What is said** is a word of 11 bytes and up. It is the whole contents of a
frame of type 15 (to everyone, not acknowledged, not passed on), or it stands at
the end of an acknowledgement or of an answer to mail:

| Bytes | What |
|---|---|
| 1 | flags: 1 the sender hands out turns (without it, this is a question for one); 2 mail stops for chat until the next word |
| 1 | how many messages the sender has waiting |
| 7 | whose turn it is, or all 0. In a question: the cloud that is asked |
| 1 | how long at the most, in half seconds |
| 1, then 2 each | the stations still waiting: the low 16 bits of the CRC-32 of the 7 bytes of each callsign |

At the end of another frame its length (1 byte) and `FA F1` follow it. No signal
report looks like that.

**A station asks** after a message of its own was lost in the last minute, if
others' mail is on the channel and the cloud was heard in the last 3 minutes. A
question that gets no answer in about 4 seconds is asked once more. After that
the station sends as it did before turns, for 5 minutes or until the cloud says
something about turns.

**The cloud answers** with whose turn it is. A turn is for one message, and
ends after about 8 seconds while people chat. It is over when the receipt is sent,
when nothing of it has been heard for a few seconds, or after the time given.
With all 0 in place of a station and a time, the channel is free for everybody
for that long: who wants to say something picks one of the 2-second slots in it.
With all 0 and no time, the turns are over. A cloud that hears transmissions
end without a whole frame, twice in 20 seconds, gives such a moment unasked.

A turn holds back only the start of other mail. Acknowledgements and answers
go as always, chat waits only while another station's turn is running, and
everybody still listens before sending. When nothing has been heard from the
cloud for 30 seconds, all goes as without turns.

**Who reads this** shows in the flags of an acknowledgement: 4 "reads turns" (a
cloud sets it only while it would hand them out), 16 "does not hear every station
that is sent to here". Without flag 4 nothing is put at the end of an answer for
that station, and it is not asked. Older versions ignore type 15.

A receipt that gives the turn to somebody else is marked `0x40`: it is not
acknowledged, and is sent again if its piece comes again.

Turns are not signed, as acknowledgements are not. A forged one can delay mail
by some seconds.

## One message for several stations

From 0.3.30 a message can be for up to 10 stations. One copy of it goes on the
air, all of them take what they need from it, and each answers in a moment of
its own. Pieces that somebody missed go once more, for everyone who missed them.

**Each station gets an ordinary message**, kind 0, with a number (ID) and a
signature of its own, and gives an ordinary signed receipt for it. So whoever
can not take part gets it the way mail has always gone: a station with an older
version, or one that is hard to reach. The text begins with a line such as
`To: KA1AAA, KB1BBB, KC1CCC` and an empty line, so that every version shows who
else has it. The number for addressee `i`, counted from 0, is the first 8 bytes
of the SHA-256 of `group `, the message's common number (8 random bytes) and
`i` in one byte.

**The shared copy** is cut into pieces as mail is:

| Bytes | What |
|---|---|
| 1, then 7 each | the clouds that have kept it on its way |
| 1 | `G` |
| 1 | how the rest is squeezed: 1, the first method, or 2, the second (see "Squeezed mail") |
| 1 | how many addressees it has in it |
| 32 | the author's key |
| 64 each | the author's signature of the message to each of them |
| 4 | the length of what follows once it is not squeezed |
| then, squeezed | the author (7), Unix time (4), 1 if it is for APRS or 0, for each addressee `i` (1), callsign (7) and for APRS the length and the callsign there; the length of the subject (1), the subject, the text |

For APRS the addressee is the iGate each time, and the text of each message is
`@aprs`, a space, the callsign, a line feed and the common text.

**Frames of type 16** go one hop and begin with a 1 or a 2, then the common
number (8 bytes). A 1 is a piece, to everyone:

| Bytes | What |
|---|---|
| 1 | which piece this is |
| 1 | how many there are |
| 1 | how many stations are asked to answer, mostly 0 until the last piece. With `0x80` the sender leaves others a moment to start after the answers |
| 3, if any are | when the first answer may begin after the end of this frame, the length of a short slot and that of a long one, all in tenths of a second |
| 9 each | a station, and two bytes that say for which addressees it is to answer, lowest bit first. The top bit (`0x8000`) asks for its key and gives it a long slot |
| 1 and 2 each, if any are | lines of chat that have come to the sender: how many, with `0x80` if there are more, and a mark for each (below) |
| then | the piece, or nothing if this only asks |

The slots follow each other in the order of the list. Everyone else leaves them
free. A station that could not begin within half a second of its slot says
nothing, and is asked again. At most 6 are asked at once.

A 2 is an answer, to the station that asked, not acknowledged:

| Bytes | What |
|---|---|
| 1 | as in TStatus: 0 if pieces are missing, or 1 if all of it is here |
| 1 | how well it hears the sender, as in an acknowledgement |
| 1 | how long a turn it needs for a line of chat that it has waiting, in tenths of a second, or 0 |
| 1 and 2 each | lines of chat that have come to it, as above |
| then, pieces missing | how many there are, and a bit for each that has come |
| then, all here | which of the addressees it has the message for as itself (2), and for which it keeps it to pass it on (2). If the first is not 0: its key (32) if that was asked for, and its signature (64) of `delivered group`, the common number, those first two bytes and its callsign (7) |

That signature stands for the receipt of each message it names.

**Chat after the answers.** All who hear the answers know who has a line, and
how long it takes. When the last slot is over those stations send it in the
order of their answers, each when the turns before its own are over, and
everybody else waits. So no two start together. A station that is late by half a
second keeps its line for the next time. Only then does the sender go on, or
leave the moment for others that it spoke of.

The mark of a line is the last 16 bits of the CRC-32 of its author's callsign
(7) and its number (4). Only its author looks for it, among the lines it wrote
in the last three minutes, and whoever does not find a line of its own in an
answer that names all sends it again.

**Clouds.** A station that is not in direct reach is answered for by the cloud
on the way to it. That cloud then does the same: it sends one copy on to all the
stations it took it for, or to the next cloud, up to 8 clouds in a row. When it
sends its copy, its sender hears that and takes it as the answer. It keeps the
receipts that come in, and sends them to the author together in one message of
kind 6, whose Ref is the common number. Its body has for each: the station (7),
the two bytes that say which addressees it signed for, its key (32) and its
signature (64). All of that is written as text in base 64, without `=` at the
end, because mailboxes with an older version only keep mail that is text.

**Who reads this** shows in the second byte of flags of an acknowledgement. A
station not heard from yet is asked with a link test first. Stations with an
older version ignore type 16, and read an acknowledgement with that byte in it.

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
| 0 | 1, the version of the format; 2 on HF for some chat, from 0.3.30 (see below) |
| 1 | the type of frame, see above |
| 2 | how many more times it may be sent on |
| 3-9 | **the station transmitting now** |
| 10-16 | the station it is for, or all `FF` for everyone |
| 17-23 | the station that wrote it first |
| 24-30 | the station it is meant for in the end |
| 31-34 | a number that tells frames apart |
| 35-36 | the length of what follows |
| then | the contents, and a CRC-32 of everything before it |

With 2 in byte 0 the header is shorter ("brief", from 0.3.30). Only chat frames to
everyone on HF have it. Bytes 1 and 3-9 are as above, so **the station
transmitting now** stands in the same place. Byte 2 has `0x80` added when that
station also wrote the frame. If it did not, the station that wrote it follows
(7 bytes). Then come the frame's number (4), the contents, and a CRC-32 of
everything before it. What is signed is the same as with the full header, which
a cloud puts back when it passes the frame on by another radio. A station uses
it only where it saves time on the air, and only while every station in the
chat and every neighbour on that radio has shown that it reads it: by flag 32
of a TAck, flag 8 of "I am here", bit 4 after receipts alone, or by using it. A
line not answered after two tries goes with the full header.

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
