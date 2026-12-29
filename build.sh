#!/bin/sh
# Builds every package into dist/.
set -eu
cd "$(dirname "$0")"
V=0.2.1
if grep -q GITHUB-USER release-keys.json && [ "${TRIAL:-}" != 1 ]; then
  echo "Put the GitHub name in release-keys.json first." >&2; exit 1
fi
rm -rf dist build && mkdir -p dist build
go_build() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X main.version=$V" -o "$3" .; }
go_build windows amd64 build/win/meshmail.exe
cp README.md build/win/README.txt; cp LICENSE build/win/LICENSE.txt
(cd build/win && python3 -m zipfile -c ../../dist/meshmail-$V-windows.zip meshmail.exe README.txt LICENSE.txt)
for A in amd64 arm64; do
  R=build/$A
  mkdir -p $R/DEBIAN $R/usr/bin $R/usr/lib/systemd/system $R/usr/share/applications $R/usr/share/doc/meshmail $R/etc/default
  go_build linux $A $R/usr/bin/meshmail
  cp LICENSE $R/usr/share/doc/meshmail/copyright; cp README.md $R/usr/share/doc/meshmail/
  cat > $R/DEBIAN/control <<C
Package: meshmail
Version: $V
Architecture: $A
Maintainer: Meshmail project <noreply@example.invalid>
Section: hamradio
Priority: optional
Recommends: xdg-utils
Description: mailbox and mesh router for amateur radio
 Runs on a simulated radio channel in this version and never transmits.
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
Description=Meshmail mailbox and mesh router
After=network.target

[Service]
EnvironmentFile=/etc/default/meshmail
ExecStart=/usr/bin/meshmail -no-browser -data /var/lib/meshmail
DynamicUser=yes
StateDirectory=meshmail
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
C
  cat > $R/usr/share/applications/meshmail.desktop <<C
[Desktop Entry]
Type=Application
Name=Meshmail
Comment=Mailbox and mesh router for amateur radio
Exec=xdg-open http://127.0.0.1:8073/
Categories=Network;HamRadio;
C
  cat > $R/DEBIAN/postinst <<'C'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload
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
go run ./cmd/release list $V 365 "${NOTES:-See the project page.}" $U
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$K/Sign release.exe" ./cmd/release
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
