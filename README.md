# Meshmail 0.2.1

A mailbox and mesh router for amateur radio in one program. This version runs
on a **simulated** radio channel. It has no real modem and never transmits.

## Start it

**Windows:** unzip, then double-click `meshmail.exe`. Windows will probably
warn about an unknown publisher, because the program is not code-signed.
Choose "More info", then "Run anyway". A window opens, then your web browser.
Closing the window stops Meshmail.

**Raspberry Pi (64-bit), Ubuntu, Debian:**

    sudo apt install ./meshmail_0.2.1_arm64.deb    # Raspberry Pi
    sudo apt install ./meshmail_0.2.1_amd64.deb    # Ubuntu or Debian PC

It runs in the background. Open http://127.0.0.1:8073 on that computer. To
open the screens from another computer, set an address and a password in
`/etc/default/meshmail`, then `sudo systemctl restart meshmail`. The password
crosses your network unencrypted, so use this only on a network you trust.

## Try this

1. Write to QK7PAL, a made-up station six hops away. It answers.
2. Write to QK7SAM, which is switched off. Watch the message wait in a
   mailbox, then switch QK7SAM on under Practice region.
3. Switch off QB2MID, the middle mountain top, and write to QK7PAL again.
   After a delay the backbone finds the way round through QB4STH.

Under Practice region you can run time up to 20 times faster.

## Two computers

On the first, open Radio and setup and tick "Let other computers join". On
the second, set "Connect to" to the practice channel on another computer and
enter the address the first one shows. Use a different callsign, or add a
number such as -1. This uses TCP port 7373, with no password.

## What is real and what is not

Real: messages, signatures, receipts, mailboxes, hop limit, route tables,
directory, retries and storage on disk. Simulated: the radio channel, with
modem73's published speeds and guessed range, collisions and loss.

Not in this version: a real modem, links to other regions
by HF or internet, relayed position beacons, and links to APRS or Winlink.

Known limits:

- Signing adds about 100 bytes to each message.
- The first key seen for a callsign is trusted. A later change is flagged.
- Hellos, routes and directory records are not signed, so a false station
  could mislead the network. This needs solving before wide use on the air.

Messages and your signing key are kept in `%AppData%\meshmail` on Windows and
`/var/lib/meshmail` for the Linux package.

## Updates

Meshmail checks for a new version once a day, and installs it when you say so,
or by itself if you switch that on. Before building, the address and the public
keys go in `release-keys.json`:

    {"url": "https://...", "threshold": 1, "keys": ["PUBLIC KEY", ...]}

The address is a GitHub project, or any website folder that serves plain files.
It can be changed on the Updates screen. `threshold` is how
many different keys must sign. The first version with a key in it has to be
installed by hand; later ones install from the Updates screen.

Meshmail starts a small launcher, which runs the newest good version. An
update goes into a spare slot, must be signed, unexpired and newer, and has to
pass a self-check within 60 seconds. Otherwise the old version comes back and
the failed one is not tried again. Mail and keys are kept outside the slots. A
release that changes the mail format must still leave mail the old one can read.

To make a release, run `NOTES="What is new" ./build.sh`. The release kit in
`dist` holds the files for the website and `Sign release.exe`, which signs them
after a double-click. Make a GitHub release from the files in its `upload`
folder and mark it as the latest. The `signed.zip` it also makes is for
installing from a file. The plugin in `wordpress/` publishes to a WordPress
site instead, if that site lets programs download.
A signature lasts one year. Keep the private key off the internet. If it is
lost, everyone has to install the next version by hand.

## Where things are in the source

- `core/` mesh frames, links, routing, mail. The `Modem` interface in
  `frame.go` is the slot for a real modem.
- `sim/` the simulated channel, the made-up region, joining over a network.
- `launcher.go`, `update.go`, `release/` updates and rollback.
- `web/`, `app.go`, `main.go` the screens and the program around them.

`go test ./...` runs the tests. `./build.sh` makes the packages.
Free to use and change under the MIT licence.
