#!/bin/sh
# Builds modem73 for Windows, PC Linux and Raspberry Pi into modem/out/.
# Meshmail's own build.sh then puts the right one inside each Meshmail program.
#
# Needs, on Debian or Ubuntu (amd64):
#   git make g++ g++-mingw-w64-x86-64-posix g++-aarch64-linux-gnu
#   libncurses-dev libhidapi-dev libudev-dev
# and, for the Raspberry Pi build, the arm64 copies of libncurses-dev,
# libhidapi-dev, libudev-dev and libudev1 unpacked (dpkg -x) under $ARM64_ROOT.
#
# modem73 is public domain (the Unlicense). The licences of what it is built
# from are gathered into modem/out/THIRD-PARTY.txt, which ships with Meshmail.
set -eu
cd "$(dirname "$0")"
HERE=$(pwd)
# The exact sources. Change these three lines to move to a newer modem73,
# and the version in radio/bundle.go to match.
LINUX_REPO=https://github.com/RFnexus/modem73.git
LINUX_REV=af5babb4cf69cf45c7a198d527e1fa4e3c5530c3
WIN_REPO=https://github.com/RFnexus/modem73-win.git
WIN_REV=cadc35dc47a3a0607bdca86e31444f9671dd0a2e
# The wide (about 6 kHz) layout comes from this fork of modem73 (Unlicense).
VER=2.5.0
ARM64_ROOT=${ARM64_ROOT:-}

W=${WORK:-$HERE/work}
mkdir -p "$W" out
get() { # repo, revision, folder
  if [ ! -d "$W/$3/.git" ]; then git clone -q "$1" "$W/$3"; fi
  git -C "$W/$3" fetch -q origin "$2" 2>/dev/null || true
  git -C "$W/$3" checkout -q "$2"
  [ "$(git -C "$W/$3" rev-parse HEAD)" = "$2" ] || { echo "wrong revision in $3" >&2; exit 1; }
}
get $LINUX_REPO $LINUX_REV modem73
get $WIN_REPO $WIN_REV modem73-win

# The first change to modem73. After every frame it receives, modem73
# refuses to transmit for a fixed second. Meshmail does its own waiting, as
# long as each neighbour's transmitter needs (a VOX interface hangs on for
# about half a second, a directly keyed one hardly at all), so the fixed
# second only slows every acknowledgement down. It is cut to 50 ms.
for d in modem73 modem73-win; do
  git -C "$W/$d" checkout -q -- kiss_tnc_impl.hh kiss_tnc.hh
  grep -q 'RX_LOCKOUT_SECONDS = 1.0f' "$W/$d/kiss_tnc_impl.hh" || { echo "the lock-out constant has moved in $d" >&2; exit 1; }
  sed -i 's/RX_LOCKOUT_SECONDS = 1.0f/RX_LOCKOUT_SECONDS = 0.05f/' "$W/$d/kiss_tnc_impl.hh"
done

# Two more small changes, from 0.3.13.
#
# The key-up delay may be as short as 20 ms, not 250: a radio keyed by a line
# is on the air in a few tens of milliseconds, and a VOX station has already
# sent its tone.
#
# The status says what the modem already knows but did not report: how long
# ago the receive audio was last over its carrier threshold, the level now,
# and whether a keying tone is being heard. Meshmail uses these to hold off
# during the first second of another station's transmission.
for d in modem73 modem73-win; do
  git -C "$W/$d" checkout -q -- kiss_tnc.cc
  grep -q 'clamp_arg("--tx-delay", argv\[++i\], 250, 2500)' "$W/$d/kiss_tnc.cc" || { echo "the key-up limit has moved in $d" >&2; exit 1; }
  sed -i 's/clamp_arg("--tx-delay", argv\[++i\], 250, 2500)/clamp_arg("--tx-delay", argv[++i], 20, 2500)/' "$W/$d/kiss_tnc.cc"
  grep -q '^    bool is_transmitting() const {' "$W/$d/kiss_tnc_impl.hh" || { echo "is_transmitting has moved in $d" >&2; exit 1; }
  sed -i 's|^    bool is_transmitting() const {|    int64_t mm_quiet_ms() const { return steady_now_ms() - last_channel_busy_ms_.load(); }\n    float mm_level_db() { return audio_ ? audio_->instant_level_db(100) : -120.0f; }\n    int64_t mm_tone_ms() const { return tone_hold_until_ms_ - steady_now_ms(); }\n&|' "$W/$d/kiss_tnc_impl.hh"
  grep -q 'cJSON_AddBoolToObject(j, "ptt_on", tnc.is_transmitting());' "$W/$d/kiss_tnc.cc" || { echo "the status code has moved in $d" >&2; exit 1; }
  sed -i 's|cJSON_AddBoolToObject(j, "ptt_on", tnc.is_transmitting());|&\n                cJSON_AddNumberToObject(j, "mm_quiet_ms", (double)tnc.mm_quiet_ms());\n                cJSON_AddNumberToObject(j, "mm_level_db", tnc.mm_level_db());\n                cJSON_AddNumberToObject(j, "mm_tone_ms", (double)tnc.mm_tone_ms());|' "$W/$d/kiss_tnc.cc"
done

# From 0.3.15: the centre of the signal can be moved, for trying what a
# radio's audio path passes above 3 kHz. modem73 has the centre frequency all
# through its code but pins it to 1500 Hz and ignores its old --freq option.
for d in modem73 modem73-win; do
  grep -q '^    config.center_freq = 1500;$' "$W/$d/kiss_tnc.cc" || { echo "the centre frequency line has moved in $d" >&2; exit 1; }
  grep -q '(arg == "-f" || arg == "--freq")' "$W/$d/kiss_tnc.cc" || { echo "the --freq option has moved in $d" >&2; exit 1; }
  sed -i 's/^    config.center_freq = 1500;$/    if (!cli_set.count("center_freq")) config.center_freq = 1500;/' "$W/$d/kiss_tnc.cc"
  sed -i '/(arg == "-f" || arg == "--freq")/{n;s/++i;/config.center_freq = std::min(6000, std::max(1000, std::atoi(argv[++i]))); cli_set.insert("center_freq");/}' "$W/$d/kiss_tnc.cc"
  sed -i 's/is deprecated, center frequency is fixed at 1500 Hz/sets the centre frequency (Meshmail build)/' "$W/$d/kiss_tnc.cc"
  grep -q 'cli_set.insert("center_freq")' "$W/$d/kiss_tnc.cc" || { echo "the --freq change did not apply in $d" >&2; exit 1; }
done

# From 0.3.29: a frame is decoded as soon as it has arrived, not 0.55 s later
# (modem/early_apply.py). Before the wide layout, which is made from the same
# file and gets it too.
for d in modem73 modem73-win; do
  git -C "$W/$d" checkout -q -- modem.hh
  python3 "$HERE/early_apply.py" "$W/$d"
done

# The wide layout, beside the standard modem, which is not touched. It is the
# same tree's own modem compiled a second time in its own namespace
# (modem/wide_modem.hh), with its #include lines taken out and two things
# changed: the symbol is 2.5 times shorter, which spreads the same 320 tones
# over 6 kHz, and the receive filter is as wide as the tones. So every mode
# the standard width has, the wide one has. modem/wide_apply.py connects it:
# an encoder and a decoder that exist only when MESHMAIL_WIDE is set, the same
# receive audio fed to both decoders, and 0x1000 added to a frame's mode to
# ask for the wide layout. Needs python3.
# (0.3.16 and 0.3.17 carried the wide layout of github.com/cgrant417/modem73fm,
# where the idea and the numbers come from. Both layouts failed to decode
# between the first two radios tried; see HANDOFF.)
for d in modem73 modem73-win; do
  rm -rf "$W/$d/wide" && mkdir "$W/$d/wide"
  for f in phy/common.hh schmidl_cox.hh modem.hh; do
    sed -e '/^#include /d' -e '/^#pragma once/d' -e '/^namespace DSP { using std::abs/d' "$W/$d/$f" > "$W/$d/wide/w_$(basename $f)"
  done
  sed -i -e 's|static const int symbol_len = guard_len \* 40;|static const int symbol_len = rate * 4 / 75; // Meshmail wide: 18.75 Hz tones, 53.3 ms symbols|' \
    -e 's|value f1 = std::max(100, center_freq - 1350);|const int half_span = tone_count * rate / (2 * symbol_len) + 150; value f1 = std::max(100, center_freq - half_span);|' \
    -e 's|value f2 = std::min(rate / 2 - 100, center_freq + 1350);|value f2 = std::min(rate / 2 - 100, center_freq + half_span);|' "$W/$d/wide/w_modem.hh"
  [ "$(grep -c 'rate \* 4 / 75' "$W/$d/wide/w_modem.hh")" = 2 ] && [ "$(grep -c 'half_span' "$W/$d/wide/w_modem.hh")" = 2 ] || { echo "the wide changes did not apply in $d" >&2; exit 1; }
  cp "$HERE/wide_modem.hh" "$W/$d/wide/wide_modem.hh"
  python3 "$HERE/wide_apply.py" "$W/$d"
done

echo "Windows..."
make -s -C "$W/modem73-win" clean >/dev/null 2>&1 || true
make -s -C "$W/modem73-win" -j"$(nproc)" VERSION=$VER 2>/dev/null
x86_64-w64-mingw32-strip -o out/modem73-windows-amd64.exe "$W/modem73-win/modem73.exe"

# Linux: the C++ runtime, ncurses and hidapi are linked in, so the only
# things asked of the computer are glibc 2.35 or newer and libudev, which
# every Debian, Ubuntu and Raspberry Pi OS of the last few years has.
linux() { # name, C compiler, C++ compiler, strip, -march, extra -I, extra -L
  echo "$1..."
  S="$W/modem73"; O="$W/obj-$1"; mkdir -p "$O"
  $2 -c -O2 -o "$O/miniaudio.o" "$S/deps/miniaudio.c"
  $2 -c -O2 -o "$O/cJSON.o" "$S/deps/cJSON.c"
  $2 -c -O2 -o "$O/shim.o" "$HERE/glibc_shim.c"
  (cd "$S" && $3 -std=c++17 -O3 $5 -w -DMODEM73_VERSION=\"$VER\" -DWITH_UI -DWITH_CM108 $6 \
    -Ideps/aicodix/dsp -Ideps/aicodix/code -Ideps/aicodix/modem -o "$O/modem73" kiss_tnc.cc \
    "$O/miniaudio.o" "$O/cJSON.o" "$O/shim.o" -static-libstdc++ -static-libgcc $7 -Wl,--allow-shlib-undefined \
    -Wl,-Bstatic -lncursesw -ltinfo -lhidapi-hidraw -Wl,-Bdynamic -ludev -lpthread -ldl -lm)
  $4 -o "out/modem73-$1" "$O/modem73"
}
linux linux-amd64 gcc g++ strip -march=x86-64-v2 -I/usr/include/hidapi ""
if [ -n "$ARM64_ROOT" ]; then
  linux linux-arm64 aarch64-linux-gnu-gcc aarch64-linux-gnu-g++ aarch64-linux-gnu-strip -march=armv8-a \
    "-I$ARM64_ROOT/usr/include/hidapi -I$ARM64_ROOT/usr/include" "-L$ARM64_ROOT/usr/lib/aarch64-linux-gnu"
else
  echo "ARM64_ROOT is not set, so no Raspberry Pi modem was built." >&2
fi

{
  echo "Meshmail carries modem73 $VER inside its program file and runs it as a"
  echo "separate program. modem73 and the parts it is built from have these licences."
  part() { printf '\n\n==== %s ====\n\n' "$1"; shift; cat "$@"; }
  part "modem73 (github.com/RFnexus/modem73 at $LINUX_REV, and modem73-win at $WIN_REV)" "$W/modem73/LICENSE"
  part "aicodix modem, by Ahmet Inan" "$W/modem73/deps/aicodix/modem/LICENSE"
  part "aicodix dsp" "$W/modem73/deps/aicodix/dsp/LICENSE"
  part "aicodix code" "$W/modem73/deps/aicodix/code/LICENSE"
  part "hidapi (used under its BSD licence)" "$W/modem73-win/deps/hidapi/LICENSE-bsd.txt"
  printf '\n\n==== cJSON ====\n\n'; sed -n '1,/\*\//p' "$W/modem73/deps/cJSON.c"
  printf '\n\n==== miniaudio ====\n\n'; awk '/^This software is available as a choice of the following licenses/,0' "$W/modem73/deps/miniaudio.h"
  if [ -f "$W/modem73-win/deps/pdcurses/README.md" ]; then printf '\n\n==== PDCurses (Windows build) ====\n\nPDCurses is in the public domain. See https://github.com/wmcbrine/PDCurses\n'; fi
  if [ -f /usr/share/doc/libncurses-dev/copyright ]; then part "ncurses (Linux builds)" /usr/share/doc/libncurses-dev/copyright; fi
} > out/THIRD-PARTY.txt
(cd out && sha256sum modem73-* > SHA256SUMS.txt && cat SHA256SUMS.txt)
