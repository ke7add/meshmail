<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo/logo-dark.svg">
  <img alt="SkyHop73" src="docs/logo/logo-light.svg" width="420">
</picture>

# SkyHop73 0.3.30

SkyHop73 brings packet radio up to date, with faster, more resilient modes
and robust automatic routing. It also gives new hams new things to do on the
air, across a wide variety of license privileges and skill levels.

It is a mailbox and mesh router for amateur radio in one program. It starts
on a **simulated** radio channel, which never transmits, so anyone can learn
on it. It can also run a **real radio** through the modem73 modem it carries
inside. On a real radio, transmit is off until you switch it on.

SkyHop73 was called Meshmail before. The program file, the packages, the
service, the data folder and the update address are still named `meshmail`,
so that stations already running keep their mail and update themselves.

**Clouds** are what hams know as repeaters and iGates: stations that pass
messages on for others, or pass positions on to the internet. An *area cloud*
(area repeater) serves the stations near it. A
*backbone cloud* (backbone repeater) also keeps the routes between clouds.

## Start it

**Windows:** unzip, then double-click `meshmail.exe`. Windows will probably
warn about an unknown publisher, because the program is not code-signed.
Choose "More info", then "Run anyway". A window opens, then your web browser.
Closing the window stops SkyHop73.

**Raspberry Pi (64-bit), Ubuntu, Debian:**

    sudo apt install ./meshmail_0.3.30_arm64.deb    # Raspberry Pi
    sudo apt install ./meshmail_0.3.30_amd64.deb    # Ubuntu or Debian PC

If Meshmail 0.3.1 or older was installed from a package on Linux and its
Updates screen says a new version "did not pass its self-check", install the
newest package over it with the same command. Older packages could not start
an update on systems that forbid running programs from the data folder. Mail
and settings are kept.

It runs in the background. Open http://127.0.0.1:8073 on that computer. To
open the screens from another computer, set an address and a password in
`/etc/default/meshmail`, then `sudo systemctl restart meshmail`. The password
crosses your network unencrypted, so use this only on a network you trust.

## First start

SkyHop73 asks for your callsign and whether to start on the practice channel
or with your radio. Then **Setup, Guide** shows what to do next, one step at a
time, and the Dashboard shows the next step until you are through or hide it.
On the practice channel the steps are to find a cloud, send a message, chat,
and see mail wait for someone. With a radio they are the sound card, the
keying, listening, turning transmit on, the transmit level test and a first
hello. The guide never turns transmit on. That step is yours, after a short
list of things to check, such as what your licence covers.

## Try this

1. Write to QK7PAL, a made-up station six hops away. It answers.
2. Write to QK7SAM, which is switched off. Watch the message wait in a
   mailbox, then switch QK7SAM on under Practice region.
3. Switch off QB2MID, the middle mountain top, and write to QK7PAL again.
   After a delay the backbone finds the way round through QB4STH.
4. Write to QK7ANN, QK7JOE and QR1VAL in one message, and see under Sent how it
   gets to each.
5. Open Chat, join, and say hello. QK7ANN, a made-up station near the west
   valley, answers, and you see under your line who got it.

Under Practice region you can run time up to 20 times faster.

## A real radio

Tested with two stations on the air: 88 of 88 test messages arrived on the
first try with 0.3.24.

You need an FM radio, a sound card interface between radio and computer, and
a way to key the radio (most interfaces, such as the Masters Communications
DRA, key through the sound chip).

Setup, Guide leads you through this. By hand:

1. Close any other program that uses the interface, such as VARA FM.
2. In Setup, Station, set "Connect to" to "A real radio, through a modem"
   and save. SkyHop73 starts its built-in modem,
   modem73, with transmit off and keying set to "listen only".
3. In Setup, Radio, choose the interface's sound card for both directions and
   how the radio is keyed, then save.
4. Watch the Stations screen. Other SkyHop73 stations appear as they are heard.
5. When you are ready to transmit, tick "Allow transmit on the real radio".
   From then on SkyHop73 keys the radio by itself: a hello every ten
   minutes, answers to other stations, and your mail.

Transmit goes back to off whenever SkyHop73 starts, except after it has
installed an update, when it comes back as it was. You are the control
operator. Every frame carries your callsign, in the modem's header and in
SkyHop73's own. Messages are signed, never encrypted.

modem73 puts every mode in 2.4 kHz of audio, so it fits a narrow FM voice
channel. SkyHop73 sends in a sturdy mode (QPSK, rate 1/2) and cuts a
long message into pieces of about 450 bytes, each acknowledged by itself.
Straight to a station in reach it can go faster. Before a long message it
asks, if it has not heard lately, how well that station hears yours, and
picks one of twelve speed steps from the answer (from 0.3.19): 8PSK at 14 dB,
then 16-QAM, 64-QAM, 256-QAM and 1024-QAM at several code rates, carrying from
1,360 to 6,808 bytes in a piece. The steps are set from one number on the
Radio page, the signal 64-QAM 2/3 needs (20 dB unless changed); the top step
needs 14 dB more than that. That table only says where a link starts.
After three long messages in a row with no piece lost, the next is tried one
step faster (from 0.3.21; 0.3.20 climbed after one, which was too eager). A
link above its table step drops back at the first lost piece; at or below it,
when more than about one piece in seven is lost. The failed step is left
alone for 20 seconds, then twice as long each time it fails again, up to five
minutes. A message under way is finished the way it was cut if it can be.
256-QAM and 1024-QAM have both worked between
two stations on the air at 26 to 28 dB. A message may be up to 60,000
characters.

From 0.3.22:

- The pieces of a long message that are sent without their own
  acknowledgement go out in one transmission: the transmitter stays keyed
  from the first to the last, in place of unkeying and keying up again
  between them. Tested only between two 0.3.22 stations.
- A run of pieces holds the channel for 12 seconds at most. Then it is
  acknowledged, and if any third station has been heard lately the sender
  waits a second or two, so that short messages get in and two stations with
  long messages take turns.
- Calls ("hellos") wait while mail is moving on the channel.
- A station holds off while its modem is in the middle of receiving a frame,
  and for a moment after a piece that has more behind it.
- A station writes down what it knows of its neighbours when it stops and
  every five minutes. Started again within ten minutes, as after an update,
  it sends at once and at the speed it had, in place of meeting everyone
  again first.
- Small files can go with a message: about 44,000 bytes in all. A file is
  carried inside the message text as a marked block of base64, so it is
  signed with the rest, relayed by any version, and readable by anyone
  listening. SkyHop73 never opens a file; it only offers to save it.
- On the Mailbox page, Ctrl-click adds a message to those chosen and
  Shift-click takes everything from the last one clicked.
- A message may now be cut into 255 pieces. 0.3.20 and 0.3.21 allowed
  60,000 characters but could number only 64 pieces, so a long message over
  a weak link (more than about 30,000 characters in sturdy pieces) was not
  delivered, and a sending station that was told which pieces were missing
  stopped with an error.

From 0.3.23:

- A long message that has to change speed on the way is no longer refused as
  damaged. What had arrived is kept, not sent again.
- A piece sent again tells the other station that its list of missing pieces
  arrived, so that list needs no acknowledgement of its own.
- With the squelch open, a station hears another key up by the receiver's
  hiss going quiet: in about a third of a second, not one. It learns this by
  itself from the first frame it receives. Not used in wide mode.
- The time shown before sending comes from this station's own radio and links.
- Positions and the iGate: see below.
- An update no longer fails with "The release site has no file named" when a
  newer version came out after the last check. If that happens on an older
  version, press "Check now", then "Install and restart".

From 0.3.24:

- The fastest speed step (1024-QAM 5/6) is used only when the far station
  reports a signal strong enough for it, not after clean messages alone. Once
  it fails it is left alone for an hour, then longer.
- Two stations that sent at the same moment do not meet again on the next try:
  with nobody else about, one goes on and the other waits to hear it.
- A receipt that comes late is still taken, and a message that reached the other
  station but did not fit together there says so.
- A list of missing pieces that is out of date by the time the channel is free
  is not sent. The first position report goes out twice, a few minutes apart.
- The Dashboard with a local map, bulletins on a cloud, a callsign in Morse, and
  a choice between stable and testing versions: see below.
- After a change of callsign, the mail under the old one is still there: choose
  it under "Mail under the callsign" on the Mailbox page.
- An update carries on where it stopped when the connection drops, has no time
  limit while anything still arrives, and shows how far it is.

From 0.3.25:

- A station can take its position from a GPS: see "Positions" below.
- The places heard from other stations stay on the map over a restart or a
  change of a radio setting.
- When both stations send at the same moment, the pieces lost no longer lower
  the speed of the next messages.
- Two stations sending long messages to a third at the same time take turns
  without running into each other, and both get through sooner.
- A station can have several radios at once, and one of them can be on HF: see
  "Several radios" and "HF" below.
- A radio can be keyed by command over its USB cable, so an FTDX3000 or an
  IC-7300 needs no interface beside it.

From 0.3.26:

- Live keyboard chat with everyone in reach: see "Chat" below.
- When both stations send at the same moment, the one that goes second keeps its
  speed too. In 0.3.25 only the first one did.
- Fewer screens in the menu, and every setting in one place, under Setup.
- The transmit level test shows again. 0.3.25 put stray text in its place.

From 0.3.28:

- Chat is much quicker beside long mail, and in a group. People come first now:
  while they talk, long mail takes longer. See "Chat" below.
- Chat repeats itself far less, most of all when a cloud's owner writes and when
  people answer each other quickly. Update the cloud and its stations together:
  one older station in the chat sends its lines more often and slows a group.
- Messages to and from people on APRS. It is off until you turn it on: see
  "Messages to and from APRS" below.
- A station with several radios uses them in a fixed order: UHF, VHF high band,
  VHF low band, HF. See "Several radios" below.
- Clouds pick the quicker of two ways to another cloud, know their routes and
  stations at once after a restart, and hardly ever send route tables over HF.
  See "Routes between clouds" below.
- A guided first setup, one step at a time.
- Mail and chat each have their own sound and their own count in the browser
  tab.
- N0CALL works on the practice channel only.
- A very busy cloud no longer stops sending on a radio until it is restarted,
  and a rare crash while a cloud could not be reached is gone.

From 0.3.29:

- Every frame is read as soon as it has arrived. The modem used to hold each
  one for half a second first. A line of chat shows up half a second sooner,
  and a station keyed directly is answered about half a second sooner too. The
  signal on the air is the same, so this needs nothing from other stations: a
  station gains by it as soon as it has 0.3.29 itself.
- Mail is squeezed (compressed) on its way to a station that can read it so,
  which takes English text in under half the bytes. Stations find out by
  themselves, from the first few answers they get from each other. One with an
  older version gets its mail as before, and a cloud in between may be of any
  version. Nothing is hidden: [docs/PROTOCOL.md](docs/PROTOCOL.md) says how to
  read it, word list included.
- A line of chat goes in a quicker mode while everyone in the chat is heard
  well, and then takes about one second on the air where it took nearly three.
  Each station says in its receipts how well it hears the others. If one of
  them is weak, has an older version or has not been heard from lately, lines
  go the sturdy way as before, and so does any line that has to go again.
- Two people who type at the same time no longer lose lines. Each answers the
  other at once, and several lines go together in one transmission.
- When stations cannot hear each other, a cloud says whose mail goes next.
- Each writer's lines are shown in the order they were written.
- The map is on the Dashboard only, no longer on the Stations page as well.

From 0.3.30:

- One message can go to up to 10 stations at once, and a list of callsigns can
  be saved under a name, such as Net: see "One message for several stations" below.
- "Write a message" picks APRS or SkyHop73 by where it last saw the callsign,
  and asks when it does not know it.
- Mail text takes about a third fewer bytes again between two stations that have
  this version.
- A bulletin comes straight after the question, with no wait in between.
- On HF, chat and short mail take less time on the air. **This has run only in
  software.**
- After someone sets SkyHop73 up again and so has a new key, a group chat stays
  quick. The Chat page says that the key is new and asks you to check it.
- When a line of chat has come but nobody has the page open at the other end, its
  writer is told so, and it does not go again and again.
- A call ("hello") no longer runs into the answer to a line of chat.
- Stations that are switched on at about the same moment find each other much
  sooner. In simulation five or six stations took up to half an hour, and now
  mostly three minutes.
- A busy cloud no longer stands still for an hour or more with calls in its queue.

Update every station, both ends together. Mail with a 0.3.22 station works, but
the older one still refuses a long message that changes speed on the way.

Routing traffic is signed, never encrypted. Mail was always signed. From
0.3.9 so is what a station says of itself (repeater, mailbox, home repeater),
route tables, directory records, answers to a search and "cannot be
delivered" notices. A station's key is learned the first time it introduces
itself; a different key later is refused until the operator accepts it on the
Stations or the Chat page. An unsigned call only shows that a station is there. Versions
before 0.3.9 do not sign, so they can exchange mail directly with 0.3.9 but
are not believed as repeaters or mailboxes: update every station together.

From 0.3.17 the standard signal sits around 2400 Hz of audio (1200 to
3600 Hz), not 1500. Every station must use the same centre, so update every
station together; the Radio page can set another.

A wider, faster layout is being tried (from 0.3.16). With "Wide mode" ticked
on the Radio page, a station's modem also sends and hears a layout about
6 kHz wide (300 to 6300 Hz of audio): modem73's own modem with a shorter
symbol, an idea taken from the modem73fm project. It
needs a radio connection that passes audio that high, such as a 9600 data
port; microphone and speaker audio does not. It is used only for full-size
pieces of mail between two stations that both have it and hear each other
well. It has three steps (8PSK, 16-QAM, 64-QAM). The receiving station says
what it measured on wide frames and the sender chooses the step from that; a
step that fails is left for ten minutes. Everything else, and everything to
or from a station without it, goes the standard way.
On the first two radios tried it has not yet decoded a frame; the Radio
page can save the last 40 seconds of receive audio as a sound file to find
out why.

Every station says in its call how long its transmitter hangs on after a
frame: up to 0.7 s for an interface that keys from the audio (VOX), hardly
anything for one keyed directly. Other stations wait that long and 0.15 s more
before answering it, and no longer. Untick "Use faster
modes" in Setup, Radio to stay in the sturdy mode.

Set the transmit audio level with the level test in Setup, Radio,
not by ear. Too loud is as bad as too quiet: on the first night on
the air a station at the default level was heard at 6 dB, and at a seventh
of that level at 20 dB, because the radio was being overdriven. The test
sends short frames to a station in reach at a row of levels, reads how well
that station says it heard each, and keeps the best. Every acknowledgement
carries that reading, so the Stations screen shows how well each station
hears you as well as how well you hear it. On Windows 11, turn off "Audio
enhancements" for the interface's input, or modem73 hears nothing.

Every frame carries your callsign as data. If you would like people listening
by ear to know who you are too, tick "Send your callsign in Morse too" in
Setup, Radio. It is off unless you do. The station then sends the callsign,
without its station number, at 19 words a minute, within about ten minutes of
anything it has sent and never twice within nine. It waits until no mail is
moving and the channel has been quiet for some seconds, takes about 4 seconds,
and works with every way of keying the radio. With VOX a quieter, higher tone
fills the gaps so that the radio stays keyed. While it is being sent your
station hears nothing, and other stations may not notice it and send over it.
It needs the built-in modem. It has worked on the air.

"Another modem you start yourself" connects to any modem with KISS over TCP,
such as Dire Wolf at 127.0.0.1:8001. Sound card, keying and speed are then
set in that modem. Every station on a channel must use the same modem.

### Several radios

"Add a radio" in Setup, Radio gives the station another one,
on another band or another frequency. Each has its own sound card, its own
keying, and its own name. A cloud with two radios passes mail from one to the
other, so a station with only VHF can reach one that has only HF.

Say under "What the radio is for" which band each one is on. Mail goes by the
first of these that works to the other station right now:

1. UHF: 70 cm and up
2. VHF high band: 1.25 m (220 MHz) and 2 m
3. VHF low band: 6 m
4. HF

- **A band works** when the other station has answered on it. If it stops
  answering, or most frames are lost, mail moves to the next band at once, in
  the middle of a message too.
- **Moving back up.** SkyHop73 asks the other station with a short frame, after
  a minute at first and then less and less often, and as soon as it hears that
  station there again. When it answers, mail goes by the higher band again.
- **Two radios in the same group:** the one that gets the mail there soonest.
- **Clouds.** Each cloud on the way picks the band for its own part. Where a
  station can be reached straight only on HF, but its cloud is in reach on VHF
  or UHF, mail goes by the cloud. A cloud on a higher band is also chosen as
  home before one on a lower band.
- **Chat and positions** are for everyone in reach, so they go out on every
  VHF and UHF radio, not only the first. Positions never go out on HF, and
  chat only if you allow it.

The Stations page shows which radio mail to each station goes by. Every station
picks for itself, so update all of them for the order to hold both ways. A
radio whose band has not been set counts as VHF high band.

### Routes between clouds

Backbone clouds tell each other which clouds they can reach. Each then picks
the way that takes the least time on the air: fewer hops first of all, a higher
band before a lower one, and among links on the same band those that carry mail
quickly and with few repeats. Between two ways that are nearly the same it
stays with the one it has, so that routes do not swing back and forth.

- **Route tables** go out every 15 minutes, on the highest band that reaches
  each neighbouring cloud and on no other. Clouds that have each other on UHF
  send none on 2 m or HF.
- **On HF** a whole table goes out about once an hour, and only if HF is the
  only way to a cloud. In between it carries only news that matters: a cloud
  that can no longer be reached, or is back.
- **After a restart** a cloud still knows its routes, if they are no older than
  they may be anyway, and which station uses which cloud.
- **Clouds on 0.3.25 or 0.3.26** work with newer ones. They go on sending their
  tables on every radio, HF too, until they are updated.

Each radio has two switches of its own:

- **Let this radio transmit.** It may send only while this and the station's
  own transmit switch are both on. A radio that has just been added, or just
  been set to HF, starts with this off.
- **Switch this radio off.** SkyHop73 then lets go of its port and its sound,
  so that another program, such as Winlink, can use it. The other radios carry
  on. Two programs cannot have one radio at the same time. If another program
  has it when you switch it on here, the screen says so.

Two radios that share an antenna, or whose antennas are close together, can
drown each other. Tick "Take turns" on both, and they never send at the same
moment. The program does not replace a filter or an antenna switch: one
radio's transmitter can damage another's receiver.

On Linux, two sound interfaces of the same kind are told apart by the USB
socket they are in, so keep each in its own. Version 0.3.24 knows only the
first radio, and only FM, so keep a VHF one first. Going back to it leaves the
others out, and changing any setting there forgets them. Transmit is then off
if the first radio only listened or was on HF.

### HF

Set "What the radio is for" to HF. SkyHop73 then uses modem73's "robust" modes
in place of the FM ones: RDM-600, and RDM-1200 for mail to a station that
reports 5 dB or more. They carry about 600 and 1,150 bits a second, are at
most 2.6 kHz wide, and stand the fading of HF. Short messages take about 15
seconds with their receipt, and a line of chat about 4 when everyone listening
has 0.3.30 or later. **This has been tried only in software so far, not yet on
the air.**

You tune the radio, on upper sideband in its data mode (DATA-USB, USB-D), with
the widest filter. All stations must be on the same dial frequency. A first
one to try is 10.144 MHz on 30 metres; listen before you send. In the United
States that takes a General licence or higher at no more than 200 watts, for
the operators of the HF stations only: others may reach them by VHF. Between
10.140 and 10.150 MHz a station may send data with nobody at the controls
(97.221). In most other places on HF, stay with it while transmit is on. Other
countries have their own rules.

Positions are not sent on HF, and a station looking for others calls less often
there.

Choose "By command" for the keying, and the make of the radio. The Radio
screen shows what to set on an FTDX3000 and an IC-7300. For a radio that is
not listed, start Hamlib's rigctld and give its address. Set the radio's own
time-out timer too, so that it lets go by itself if the computer stops in the
middle of a transmission.

## The dashboard and the local map

The program opens on the Dashboard: how the station is doing, a map of the
stations around it, short messages, and a list of who has been heard. Choose
a station on the map or in the list to write to it. A short message is up to
75 characters and goes as ordinary mail without a subject.

The map needs this station's latitude and longitude, from the Positions
screen. They need not be shared. "Get the map" then downloads the area around
you, about 10 to 25 MB, once, and it works without internet from then on. It
works anywhere in the world. The roads come from OpenFreeMap and the hills from
Amazon's public data; both can tell roughly where you are from what is asked
for, so nothing is fetched until you press the button. Under Map options you can
get the map for somewhere else before you travel, and carry it to a computer
without internet as a file. Without it, stations still show with their distances.

Map data: OpenFreeMap © OpenMapTiles Data from © OpenStreetMap contributors,
under the [Open Database License](https://opendatacommons.org/licenses/odbl/1-0/).
United States and global terrain data courtesy of the U.S. Geological Survey.
Canada terrain data contains information licensed under the Open Government
Licence – Canada. `maps/LICENSE.txt` has the full credits, and `maps/README.md`
says how the map is made.
## Positions and aprs.fi

A station can tell the mesh where it is, and a station with internet can pass
that on to APRS-IS, the network aprs.fi reads. Both are off until you switch
them on, in Setup under "My position" and "iGate to APRS". The map on
the Dashboard shows everyone whose place is known. Both have worked with two stations on the air
and the real APRS-IS.

**Sharing your position** publishes where you are. Anyone listening can read
it, and once an iGate has passed it on it is on public maps. aprs.fi keeps it
for up to two years and does not remove it on request. Type in a latitude and
longitude, or a UTM place such as `10T 634960 4879840`. Places are kept, sent
and shown to about a metre, and go to APRS-IS as exactly as APRS can carry
them. The map symbol is a cloud unless you pick another. A report is signed, goes out every 30 minutes (10 at the least) and only while
transmit is on, waits for mail to pass, and is not acknowledged. The hop limit
is 2 unless changed: your own transmission and one cloud. Clouds pass
each report on once, never further than 4 hops, and at most one a minute for a
station. Tick "For the mesh only" to ask iGates to leave yours out.

**The internet cloud (iGate)** needs a real radio, internet, and your own APRS-IS passcode.
It goes one way unless you also pass on messages (below): nothing from the internet reaches the radio. It passes on
only signed reports, at most one a minute for a station, and none whose clock
is more than 15 minutes off. Give it a callsign and number that no other APRS
program of yours is using. The passcode is kept in the file `aprs-passcode`
in the data folder, readable by you alone; no screen or log shows it. APRS-IS
does not encrypt it on the way to the server.

**Messages to and from APRS.** An iGate can also pass short messages, both ways.
This is a switch of its own, off to begin with, under Setup, "iGate to APRS". It
has been tried only in simulation, with a stand-in for APRS-IS.

- *From a phone to SkyHop73:* send an ordinary APRS message to the station's
  callsign, such as KE7ADD-2. The iGate sends it on as mail. The phone is told
  it arrived only when the station itself has it, which takes longer than usual
  on APRS, so the phone's program may try more than once. The station gets it once.
- *From SkyHop73 to APRS:* press Reply, or Write a message. Under "Send it
  by" the form picks APRS or SkyHop73 by where it last saw the callsign, and asks
  when it does not know it. A message that waits in Sent as SkyHop73 mail for
  someone on APRS has a button to send it there instead. Up to 67 characters, sent under your own callsign through an iGate,
  usually your home cloud. Your Sent folder says whether the other side
  confirmed it. The iGate tries six times in about 15 minutes.
- The phone needs a callsign and number that no SkyHop73 station uses.
- A station that is off or out of reach gets its message when it is back, within
  a day. After that it is dropped.
- Messages from APRS are marked "not verified" everywhere. The signature on them
  is the iGate's. Older versions show them as mail from the iGate with "APRS, not
  verified" as the subject. To answer, a station needs 0.3.28.
- If two iGates hear the same message, the station's own home cloud passes it on.
  Should both do so, the station still gets it once.

*If you run the iGate:* text from strangers goes out on your transmitter, under
your callsign. It does so only while you have both switched this on and switched
transmit on. In the United States, rule 97.219 makes the first station to pass a
message on answer for what it says unless it knows who sent it, and a callsign
on APRS-IS proves little. So look through the list on that page, which keeps
what was passed on for 30 days, and block whoever does not belong on the air.
One press stops everything still waiting at your iGate, and tells those who were
writing to APRS that it was not sent. What another cloud already keeps for a
station is out of your hands, and goes to that station or is dropped after a day. Only messages to your own stations
are let in: at most 1 a minute and 10 an hour for one station, 10 an hour from
one sender and 30 an hour in all. Other countries have other
rules. This is our reading of the rules, not legal advice.

*If you run a cloud with an HF radio:* the rules for a station that sends by
itself are stricter on HF, so messages from APRS are kept off it. From 0.3.28
neither an iGate nor a cloud sends one on by HF. The message waits for another way,
and is dropped after a day. What remains:

- A cloud with a version before 0.3.28 does not know these messages, and sends them by
  HF like any other. Update every cloud that has an HF radio.
- A cloud that only passes a message on, without keeping it, knows it by its
  first piece. A message from APRS is nearly always a single piece. Should one come in
  several, later pieces can still go out on HF.
- This is only about messages *from* APRS. A message a station writes *to* APRS,
  and the notice of what became of it, go by HF like other mail.

If that is not enough for you, untick "Let this radio transmit" for the
HF radio, under Setup, Radio, while you are away from it.

**From a GPS.** The place can come from a GPS instead of being typed in. Pick
it under "Where the place comes from" in Setup, My position. "Whichever is
found" takes, in this order, the GPS that `gpsd` looks after on Linux, a Garmin
USB one, another USB one that says it is a GPS (most u-blox ones do), and the one built into a Windows
computer. Many GPS units have a plain USB serial chip and look just like a
radio's cable. Opening a cable's port can key the radio for a moment, so those
are only listed, for you to pick. The port that keys your radio is never
opened. Any unit that sends NMEA works, at any usual speed, and it is found again
after being unplugged. For a built-in GPS, switch on "Let desktop apps access
your location" in Windows. Only places from satellites are used, never Windows'
guesses from Wi-Fi.

**A Garmin GPS 18x USB**, and older Garmin units like it, has no serial port and
sends no NMEA. SkyHop73 talks to it in Garmin's own language, so Spanner or
GpsGate is not needed. Close them, as only one program can use it at a time.

- *Windows* needs a driver. Install "USB Drivers" (2.3.1.2, from 2015) from
  Garmin's support page for the GPS 18x, then plug the unit in again.
- *If Windows refuses that driver*, try the one Windows comes with. In Device
  Manager, right-click the GPS and choose Update driver, Browse my computer, Let
  me pick from a list, Universal Serial Bus devices, WinUsb Device. Other Garmin
  programs cannot use it then, until you put Garmin's driver back. This way is
  not yet tried at all.
- *Linux and Raspberry Pi* have the driver, `garmin_gps`, and normally load it by
  themselves. It works with or without `gpsd`.

Using a GPS shares nothing by itself. The screen shows the place first, and the
local map follows it. Once shared, a report also carries speed, heading and
height, and aprs.fi gets them too. A moving station reports more often: every 3
minutes at highway speed and less often in town, and also at corners and when it
stops somewhere new, but never twice within 2 minutes. Standing still it averages the
place and keeps to the usual interval. If the GPS loses its satellites for more
than a minute nothing is sent until they are back. You answer for keeping your
symbol right: a car is under "Map symbol". A real GPS 18x USB answers on
Windows, but a place from real satellites has not been checked yet.

Going on a real radio from practice switches both off. Practice stations never
reach the internet. Versions up to 0.3.22 ignore position reports and do not
pass them on, so the cloud between two stations has to be updated too.

## One message for several stations

From 0.3.30 you can write to up to 10 stations at once. Put commas between the
callsigns under "To". **One copy goes on the air, all of them hear it, and each
answers in a moment of its own**, so their answers do not run into each other. A
piece that somebody missed is sent once more, for everyone who missed it.

- *Under Sent* you see one message, and for each station whether it was
  delivered.
- *A station too far away* is reached through a cloud. The cloud gets one copy
  too, and sends one on to all it can reach. For this, the clouds on the way
  need 0.3.30 as well.
- *A station with an older version*, or one that does not answer, gets its own
  copy by itself, the way mail always went.
- *Nobody waits for a station that is missing.* Those heard lately get the
  message first. Then those not heard for 15 minutes get theirs, and stations
  nobody knows a way to are looked for.
- *Everyone sees who else has it*: the message begins with "To:" and the
  callsigns. "Reply to all" answers all of them.
- *On APRS* it works too. One copy goes to the iGate, which writes to each
  callsign, and you see who confirmed it. One message goes to APRS or to
  SkyHop73 stations, not to both.

**Saved groups.** If you often write to the same stations, press "Save these as a
group" under "To" and give it a name, such as Net. From then on, press its
button or type its name. The groups are kept on your computer only.

## Bulletins

A cloud (a repeater) can keep a bulletin board that any station may read, like
the packet BBSs of old. It is off until the cloud's owner switches it on in
Setup, Bulletin board. It has worked between two stations on the air.

**Reading.** Pick a cloud and press "Get titles". Only titles you do not have
yet are sent, and the text of a bulletin only when you fetch it. What you have
fetched stays on your computer until it expires. Nothing is fetched unless you
ask, and nothing about the board is sent on a timer. From 0.3.30 a bulletin comes
straight after the question, with no acknowledgement and wait in between: a short
one takes about 7 seconds in place of 14 through two real modems joined in
software. Both stations need 0.3.30 for that. With older ones the board works as
before.

**Posting.** A bulletin has a title and up to 2,000 characters, no files, and
stays up for 1 to 30 days as you choose. It travels like mail: it waits in a
mailbox if the cloud is off, and a signed receipt comes back. It is signed, so
nobody can change it on the way, and anyone can read it. You can take it back.

**Running a board.** There are up to five threads, each with a name you choose
and its own switch. One is enough. A thread that is off is hidden, and its
bulletins return if it goes on again before they expire. Each thread keeps its
newest 10. A new station's first bulletin waits for your approval unless you
turn that off. You can remove any bulletin and block any station; blocking
stops its bulletins and not its mail. The board is in `board.json` in the
station's folder.

All of it gives way to private mail. In simulation a short message sent while
another station read bulletins one after another took about 4 seconds longer on
average. Clouds up to 0.3.23 pass questions and bulletins on but cannot keep a
board.

## Chat

On the Chat screen everyone in reach types to everyone at once, like a net or
a round table. A Technician with one VHF radio can take part. It is live: a
line is up to 200 characters, and nobody keeps it for a station that is off.
For that, write a message. It has worked between
two stations on the air.

**How far.** Your own transmission and one cloud, unless you choose otherwise
(1 to 4 hops). Every cloud sends the line again, at most 12 frames a minute for
one station. Clouds up to 0.3.25 do not pass chat on, and stations up to 0.3.25
do not show it.

**Who got it.** Under your own line you see which cloud passed it on and which
stations say they got it. With up to three others in the chat each says so by
itself, and a line that somebody missed is sent once more (twice more
if nobody at all was heard to get it). In a larger company
that would fill the channel, so a station says it only along with its own next
line. A station says it only while it is in the chat and a screen has been open
in the last ten minutes. You can read along without joining, and then yours
sends nothing.

**In a group.** With three or more stations one of them leads, as in a net: a
cloud if there is one, otherwise a station that hears all the others. It is all
automatic. While people speak one at a time it only says that it has each line,
and in simulation a line reaches four others in about 4 seconds. When lines
start to meet on the air it sends several on in one go and says who goes next.
With a cloud and three stations typing whenever they like, about 3 lines in 100
then missed someone, and 35 in 100 without it. It also carries lines between two
stations that cannot hear each other. That takes about 8 seconds, and about 10 in 100 still
miss someone when all type at once. It works when everyone in the chat has
0.3.28 or later. With one older station among them, chat goes as it did before.

**Turns for mail.** Stations that reach the same cloud often cannot hear each
other, so each used to start sending in the middle of the other's message. Now
the cloud says whose mail goes next. In simulation, two messages of 7500
characters from two such stations took about 45 seconds together, and more than
four minutes before. While people chat there, mail stops every ten seconds or so
to let them talk: mail takes longer, and far fewer lines of chat are lost.
Nothing changes where everyone hears everyone, on a quiet channel, or where two
clouds hear each other. The cloud and the stations need the version after
0.3.28. Older ones go on as before, beside the rest.

**Telling mail from chat.** Each has its own sound and its own count. Mail is a
bell that rises, chat is two low knocks. The browser tab shows both counts: mail
in a red square on the left, chat in a round teal one on the right. Each sound
can be switched off in Setup, Station. A browser plays no sound until you have
clicked on the page once.

**While mail is moving.** Chat goes first. A line written at either end of a
long message goes out in the same transmission as its next piece or answer, and
a third station speaks in the gaps left for it. For three minutes after a line,
long mail goes in short pieces, one at a time, so that the next moment for a
line is never far off. In simulation with strong signals half the lines arrived
within about 6 seconds and nine in ten within about 11, or 15 with one frame in
seven spoiled. The first line of a talk can wait longer, for the run of mail
that is on the air.

Mail pays for that while people are talking: a message of 56,000 characters took
about 1.8 times as long in the same simulation, or a little over twice as long
with a third station. Without chat it is as fast as before. Every station needs
this version for the full gain.

While just two stations are in the chat and hear each other, a cloud that is one
of them does not send the other's lines again. Someone who only reads along, and
cannot hear the writer, misses those until joining the chat.

**Two who type at the same time.** Each answers what comes at once, and lines
written meanwhile go together in one frame. In simulation, with both typing five
lines about 3 seconds apart, none was lost and nine in ten arrived within 12
seconds. Before 0.3.29 up to one in ten was lost that way.

A line still waiting after two minutes is not sent, and the screen says so.
Transmit has to be on: a line typed with it off is refused, not kept.

**HF.** A line takes about 4 to 7 seconds on HF. A station that also has another
radio keeps chat off HF until "Chat on HF too" is ticked, and so does a cloud
with what it passes on. What a cloud hears on HF it does pass on to VHF. A
station with HF alone uses it.

**After a reinstall.** A station that is set up again without its old folder has a
new key. The Chat screen says so and marks its lines until you accept the key,
there or on the Stations page. Ask its owner first, by phone or in person: it
could be someone else with that callsign. Chat stays as quick meanwhile, but
clouds do not pass its lines on until their owners accept the key too.

Lines are signed, never encrypted, and anyone can read them. One from a station
whose key is not known yet is shown and marked. The last 200 lines are in
`chat.json` in the station's folder until you clear them.

## Two computers

On the first, open Setup, Station and tick "Let other computers join". On
the second, set "Connect to" to the practice channel on another computer and
enter the address the first one shows. Use a different callsign, or add a
number such as -1. This uses TCP port 7373, with no password.

## What is real and what is not

Real: messages, signatures, receipts, mailboxes, hop limit, route tables,
directory, retries and storage on disk, and the modem when "A real radio" is
chosen. Simulated: the practice channel, with guessed range, collisions and loss.

Not in this version: links to other regions by internet, and links to Winlink. HF is in this version, but has not been tried on the air.

Known limits:

- Signing adds about 100 bytes to each message.
- The first key seen for a callsign is trusted. A later change is flagged.
- A plain, unsigned hello shows only that a station is there. What a station
  says of itself, routes and directory records count only when signed.

Messages and your signing key are kept in `%AppData%\meshmail` on Windows and
`/var/lib/meshmail` for the Linux package.

## Updates

SkyHop73 checks for a new version once a day, and installs it when you say so,
or by itself if you switch that on. Before building, the address and the public
keys go in `release-keys.json`:

    {"url": "https://...", "threshold": 1, "keys": ["PUBLIC KEY", ...]}

The address is a GitHub project, or any website folder that serves plain files.
It can be changed in Setup, Updates, where the owner also chooses between
stable versions, the default, and testing versions. `threshold` is how
many different keys must sign. The first version with a key in it has to be
installed by hand; later ones install from Setup, Updates.

SkyHop73 starts a small launcher, which runs the newest good version. An
update goes into a spare slot, must be signed, unexpired and newer, and has to
pass a self-check within 60 seconds. Otherwise the old version comes back and
the failed one is not tried again. Mail and keys are kept outside the slots. A
release that changes the mail format must still leave mail the old one can read.

**Stable and testing.** A GitHub release marked as a pre-release is a testing
version. Only stations set to Testing see it: they take the highest version
number of all releases, stable or not. All others follow the release that
GitHub calls the latest, which is never a pre-release. A station put back on
Stable stays on its testing version until a newer stable one is out, unless its
owner presses "Go back". So everything on disk must also stay readable to the
current stable version, not only to the version before. A station cannot go
back past the version that was installed by hand. An update address that is
not on GitHub has stable versions only.

To make a release, run `NOTES="What is new" ./build.sh`. The release kit in
`dist` holds the files for the website and `Sign release.exe`, which signs them
after a double-click and then gives the address of a release page with
"Set as a pre-release" already ticked. Add the files from its `upload` folder
there and publish: it is now a testing version. When it has proved itself, edit
that same release on GitHub, untick "Set as a pre-release", tick "Set as the
latest release" and save. Nothing is built, signed or uploaded again, and
stations that tested it have it already. So never give a testing version a
number that a different build will use. The `signed.zip` it also makes is for
installing from a file. The plugin in `wordpress/` publishes to a WordPress
site instead, if that site lets programs download.
A signature lasts one year. Keep the private key off the internet. If it is
lost, everyone has to install the next version by hand.

## Where things are in the source

- `core/` mesh frames, links, routing, mail. The `Modem` interface in
  `frame.go` is the slot for a real modem.
- `core/bands.go` which radio is used where several reach a station.
- `core/routing.go` routes between backbone clouds and what a hop costs,
  `core/tables.go` on which radio route tables go out and how often,
  `core/keeproutes.go` what is kept over a restart (`routes.json`).
- `core/group.go` one message for several stations, `groups.go` saved groups.
- `core/board.go`, `board.go` the bulletin board.
- `core/chat.go`, `chat.go`, `web/chat.js` live chat; `core/ride.go` chat that
  goes along with mail.
- `web/guide.js` the first screen and the guided setup.
- `sim/` the simulated channel, the made-up region, joining over a network.
- `radio/` the real modem: KISS over TCP, running modem73, choosing modes.
- `aprs/`, `aprs.go` the gateway to APRS-IS, and `core/outside.go` messages to and from it.
- `gps/` finds and reads a GPS: NMEA on a port, Garmin's USB protocol, `gpsd`, or
  Windows' location service. It reaches a station as a `PositionSource` (`core/position.go`).
- `modem/build.sh` fetches and builds modem73 for the three kinds of computer.
- `launcher.go`, `update.go`, `release/` updates and rollback.
- `web/`, `app.go`, `main.go` the screens and the program around them.

`go test ./...` runs the tests. `modem/build.sh` builds modem73, then
`./build.sh` makes the packages. The radio tests run two real copies of
modem73 joined by audio in software, and take a few minutes; `go test -short
./...` skips them.

Free to use and change under the MIT licence. modem73 is public domain;
the licences of its parts are in THIRD-PARTY.txt in each package.
