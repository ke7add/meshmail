#!/bin/sh
# Builds every package into dist/.
set -eu
cd "$(dirname "$0")"
V=0.3.26
if grep -q GITHUB-USER release-keys.json && [ "${TRIAL:-}" != 1 ]; then
  echo "Put the GitHub name in release-keys.json first." >&2; exit 1
fi
rm -rf dist build && mkdir -p dist build
# Each Meshmail program carries modem73 for its own kind of computer, made
# beforehand by modem/build.sh. NOMODEM=1 builds without it.
if [ "${NOMODEM:-}" != 1 ]; then
  for f in modem73-windows-amd64.exe modem73-linux-amd64 modem73-linux-arm64 THIRD-PARTY.txt; do
    [ -f modem/out/$f ] || { echo "modem/out/$f is missing. Run modem/build.sh first, or set NOMODEM=1." >&2; exit 1; }
  done
fi
go_build() {
  rm -f radio/bin/modem73 radio/bin/modem73.exe
  if [ "${NOMODEM:-}" != 1 ]; then
    if [ $1 = windows ]; then cp modem/out/modem73-$1-$2.exe radio/bin/modem73.exe; else cp modem/out/modem73-$1-$2 radio/bin/modem73; fi
  fi
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X main.version=$V" -o "$3" .
}
notices() { if [ "${NOMODEM:-}" != 1 ]; then cp modem/out/THIRD-PARTY.txt "$1"; else : > "$1"; fi; }
go_build windows amd64 build/win/meshmail.exe
# The logo at the top of the README is HTML, which Notepad would show as such.
sed '/<picture>/,/<\/picture>/d' README.md | sed '/./,$!d' > build/win/README.txt; cp LICENSE build/win/LICENSE.txt; notices build/win/THIRD-PARTY.txt
(cd build/win && python3 -m zipfile -c ../../dist/meshmail-$V-windows.zip meshmail.exe README.txt LICENSE.txt THIRD-PARTY.txt)
for A in amd64 arm64; do
  R=build/$A
  mkdir -p $R/DEBIAN $R/usr/bin $R/usr/lib/systemd/system $R/usr/share/applications $R/usr/share/doc/meshmail $R/etc/default
  go_build linux $A $R/usr/bin/meshmail
  cp LICENSE $R/usr/share/doc/meshmail/copyright; cp README.md $R/usr/share/doc/meshmail/; notices $R/usr/share/doc/meshmail/THIRD-PARTY.txt
  cat > $R/DEBIAN/control <<C
Package: meshmail
Version: $V
Architecture: $A
Maintainer: Meshmail project <noreply@example.invalid>
Section: hamradio
Priority: optional
Recommends: xdg-utils
Description: SkyHop73, a mailbox and mesh router for amateur radio
 Practices on a simulated radio channel, and can run a real radio through
 the modem73 modem it carries. Transmit is off until its owner turns it on.
C
  echo /etc/default/meshmail > $R/DEBIAN/conffiles
  cat > $R/etc/default/meshmail <<C
# To open the screens from other computers, use 0.0.0.0:8073 here and set a
# password of at least 8 characters. Any user name works with it.
MESHMAIL_LISTEN=127.0.0.1:8073
MESHMAIL_PASSWORD=
C
  chmod 640 $R/etc/default/meshmail
  cat > $R/usr/lib/systemd/system/meshmail.service <<C
[Unit]
Description=SkyHop73 mailbox and mesh router
After=network.target

[Service]
EnvironmentFile=/etc/default/meshmail
ExecStart=/usr/bin/meshmail -no-browser -data /var/lib/meshmail
DynamicUser=yes
# Newer systemd mounts the state directory noexec for a DynamicUser service.
# Meshmail copes by itself (see exe/), so nothing is asked of systemd here.
# For a real radio: the sound card, a serial keying line, and the keying
# pin of a CM108 sound chip (see the udev rule this package installs).
SupplementaryGroups=audio dialout
StateDirectory=meshmail
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
C
  mkdir -p $R/usr/lib/udev/rules.d
  cat > $R/usr/lib/udev/rules.d/60-meshmail-cm108.rules <<C
# Lets Meshmail's modem key a radio through a C-Media sound chip (CM108,
# CM119 and relatives, as on DRA, RIM and AIOC interfaces).
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", ATTRS{idVendor}=="0d8c", GROUP="audio", MODE="0660"
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", ATTRS{idVendor}=="1209", ATTRS{idProduct}=="7388", GROUP="audio", MODE="0660"
C
  cat > $R/usr/share/applications/meshmail.desktop <<C
[Desktop Entry]
Type=Application
Name=SkyHop73
Comment=Mailbox and mesh router for amateur radio
Exec=xdg-open http://127.0.0.1:8073/
Categories=Network;HamRadio;
C
  cat > $R/DEBIAN/postinst <<'C'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
  udevadm control --reload-rules 2>/dev/null || true
  if [ -z "$2" ]; then systemctl enable meshmail.service; fi
  systemctl restart meshmail.service || true
fi
C
  cat > $R/DEBIAN/prerm <<'C'
#!/bin/sh
set -e
if [ "$1" = remove ] && [ -d /run/systemd/system ]; then
  systemctl disable --now meshmail.service || true
fi
C
  chmod 755 $R/DEBIAN/postinst $R/DEBIAN/prerm
  dpkg-deb --root-owner-group -Zxz --build $R dist/meshmail_${V}_$A.deb
done
# The release kit: files for the website, and the program that signs them. They
# end in .bin because many web hosts refuse .exe. Nothing is signed here.
K=build/kit/meshmail-$V-release-kit; U=$K/upload
mkdir -p $U
cp build/win/meshmail.exe $U/meshmail-$V-windows-amd64.bin
cp build/amd64/usr/bin/meshmail $U/meshmail-$V-linux-amd64.bin
cp build/arm64/usr/bin/meshmail $U/meshmail-$V-linux-arm64.bin
rm -f radio/bin/modem73 radio/bin/modem73.exe
if [ "${NOMODEM:-}" != 1 ] && [ -f "modem/out/modem73-$(go env GOOS)-$(go env GOARCH)" ]; then cp "modem/out/modem73-$(go env GOOS)-$(go env GOARCH)" radio/bin/modem73; fi
go run ./cmd/release list $V 365 "${NOTES:-See the project page.}" $U
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.project=$(python3 -c 'import json; print(json.load(open("release-keys.json"))["url"])')" -o "$K/Sign release.exe" ./cmd/release
M="build/key/Meshmail key maker"; mkdir -p "$M"
cp "$K/Sign release.exe" "$M/Make signing key.exe"
(cd build/key && python3 -m zipfile -c ../../dist/meshmail-key-maker.zip "Meshmail key maker")
(cd wordpress && python3 -m zipfile -c ../dist/meshmail-wordpress-plugin.zip meshmail-updates)
(cd build/kit && python3 -m zipfile -c ../../dist/meshmail-$V-release-kit.zip meshmail-$V-release-kit)
git ls-files | python3 -c "
import sys, zipfile
z = zipfile.ZipFile('dist/meshmail-$V-source.zip', 'w', zipfile.ZIP_DEFLATED)
for f in sys.stdin.read().split('\n'):
    if f: z.write(f, 'meshmail-$V/' + f)"
(cd dist && sha256sum *.zip *.deb > SHA256SUMS.txt)
ls -l dist
