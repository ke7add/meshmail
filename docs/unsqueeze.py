#!/usr/bin/env python3
"""Reads a message squeezed by SkyHop73's second method, without SkyHop73.

    python3 unsqueeze.py words2.txt message.bin FROM TO NUMBER [KEY]

message.bin is what the pieces of a message (TData) make up, put together.
FROM and TO are the stations in the frames that carried them, as in KE7ADD-4,
and NUMBER is the message's number, which begins each piece, in hex. KEY is
the sender's public key in hex; the message is shown without it too.
docs/PROTOCOL.md, "The second method", describes each step. words2.txt is in core/.
"""
import sys

M32 = 0xFFFFFFFF
SQUASH = [1, 2, 3, 6, 10, 16, 27, 45, 73, 120, 194, 310, 488, 747, 1101, 1546, 2047, 2549, 2994, 3348, 3607,
          3785, 3901, 3975, 4022, 4050, 4068, 4079, 4085, 4089, 4092, 4093, 4094]
squash = [(SQUASH[i >> 7] * (128 - (i & 127)) + SQUASH[(i >> 7) + 1] * (i & 127) + 64) >> 7 for i in range(4096)]
stretch = []
for x in range(-2047, 2048):
    while len(stretch) <= squash[x + 2048]:
        stretch.append(x)
stretch += [2047] * (4096 - len(stretch))
STEP = [655360 // (10 * n + 13) for n in range(61)]


def mix(a, b):
    h = (a * 0x2F0B4C47 + b * 0x9E3779B1 + 0x01234567) & M32
    return h ^ h >> 15


def quot(a, b):
    """Division that drops the fraction, for numbers below zero too."""
    return a // b if a >= 0 else -(-a // b)


class Mixer:
    def __init__(self):
        self.mem = [{} for _ in range(10)]  # place -> [chance, times seen, check]; not there: [32768, 0, 0]
        self.ctx = [0] * 10
        self.weights = [{}, {}, {}]  # row -> 23 weights; not there: all 10000
        self.trust = [32768] * 32
        self.seen = bytearray()
        self.c0, self.bit = 1, 0
        self.word = [0, 0, 0]
        self.last, self.start, self.held = {}, 0, 0
        self.contexts()
        self.predict()

    def contexts(self):
        h, n = 0, len(self.seen)
        for o in range(1, 7):
            h = mix((h + o) & M32, (self.seen[n - o] if n >= o else 0) + 1)
            self.ctx[o] = h
        w = self.word
        self.ctx[7] = mix(w[0], 77)
        self.ctx[8] = mix(w[0], (w[1] + 99) & M32)
        self.ctx[9] = mix(w[1], (w[2] + mix(w[0], 5)) & M32)

    def held_row(self):
        return self.held if self.held < 16 else min(15 + (self.held - 15) // 4, 31)

    def predict(self):
        says, self.at, longest = [], [], 0
        for i in range(10):
            h = mix((self.ctx[i] + i * 0x3D4D51CB) & M32, self.c0)
            at, chk, mem = h >> 15, h & 255, self.mem[i]
            s = mem.setdefault(at, [32768, 0, 0])
            if i > 1 and s[2] != chk:
                other = mem.setdefault(at ^ 1, [32768, 0, 0])
                if other[2] == chk:
                    s = other
                else:
                    if other[1] < s[1]:
                        s = other
                    s[:] = [32768, 0, chk]
            self.at.append(s)
            if s[1]:
                p = s[0] >> 4
                says += [stretch[p], quot((p - 2048) * min(s[1], 16), 16)]
                if 0 < i < 7:
                    longest = i
            else:
                says += [0, 0]
        rep, a, b = 0, 0, 0
        if self.held:
            c = self.seen[self.start] | 256
            if c >> (8 - self.bit) == self.c0:
                rep = 2 if self.held > 15 else 1
                p = self.trust[self.held_row()] >> 4
                a, b = max(stretch[p], 0), p - 2048
                if not c >> (7 - self.bit) & 1:
                    a, b = -a, -b
            else:
                self.held = 0
        self.says = says + [a, b, 256]
        rows = (self.c0, self.seen[-1] if self.seen else 0, (longest * 3 + rep) * 8 + self.bit)
        self.rows = [self.weights[k].setdefault(r, [10000] * 23) for k, r in enumerate(rows)]
        self.said, total = [], 0
        for w in self.rows:
            x = max(-2047, min(2047, sum(p * q for p, q in zip(w, self.says)) >> 16))
            self.said.append(squash[x + 2048])
            total += x
        self.p = max(1, min(4095, squash[quot(total, 3) + 2048]))

    def learn(self, y):
        for w, said in zip(self.rows, self.said):
            wrong = ((y << 12) - said) * 6
            for i, x in enumerate(self.says):
                w[i] += (x * wrong + 8192) >> 14
        for s in self.at:
            s[0] += (y * 65535 - s[0]) * STEP[s[1]] >> 16
            s[1] = min(s[1] + 1, 60)
        if self.held:
            r = self.held_row()
            if self.seen[self.start] >> (7 - self.bit) & 1 == y:
                self.trust[r] += (65535 - self.trust[r]) >> 6
            else:
                self.trust[r] -= self.trust[r] >> 6
                self.held = 0
        self.c0 = self.c0 << 1 | y
        self.bit += 1
        if self.bit == 8:
            self.letter(self.c0 & 255)
        self.predict()

    def letter(self, c):
        self.seen.append(c)
        self.c0, self.bit = 1, 0
        if 65 <= c <= 90:
            c += 32
        if 97 <= c <= 122 or c == 39 or c >= 128:
            self.word[0] = mix(self.word[0], c)
        elif self.word[0]:
            self.word = [0, self.word[0], self.word[1]]
        if self.held:
            self.start += 1
            self.held += 1
        n = len(self.seen)
        if n >= 5:
            h = 0
            for b in self.seen[-5:]:
                h = mix(h, b)
            h >>= 16
            if not self.held:
                self.start = self.last.get(h, 0)
                while 0 < self.start and self.held < 60 and self.start > self.held and \
                        self.seen[self.start - self.held - 1] == self.seen[n - 1 - self.held]:
                    self.held += 1
                if self.held < 4:
                    self.held = 0
            self.last[h] = n
        self.contexts()


def unmix(data, length, words):
    m = Mixer()
    for c in words:
        for k in range(7, -1, -1):
            m.learn(c >> k & 1)
    data += bytes(8)
    v, at, lo, hi = int.from_bytes(data[:4], "big"), 4, 0, M32
    for _ in range(length * 8):
        mid = lo + ((hi - lo) * m.p >> 12)
        y = int(v <= mid)
        if y:
            hi = mid
        else:
            lo = mid + 1
        m.learn(y)
        while (lo ^ hi) >> 24 == 0:
            lo, hi = lo << 8 & M32, hi << 8 & M32 | 255
            v = v << 8 & M32 | (data[at] if at < len(data) else 0)
            at += 1
    return bytes(m.seen[len(words):])


def call(b):
    n, s = int.from_bytes(b[:6], "big"), ""
    while n:
        s, n = s + " ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/."[n % 40], n // 40
    return s + ("-%d" % b[6] if b[6] else "")


def read(b, words, sender, addressee, number, key=None):
    """The message as a dict. b is the pieces put together."""
    b = b[1 + 7 * b[0]:]  # the mailboxes that have kept it
    if b[:2] != b"Z\x02":
        raise ValueError("not squeezed by the second method")
    flags, sig, b = b[2], b[3:67], b[67:]
    if not flags & 16:
        key, b = b[:32], b[32:]
    time, b = int.from_bytes(b[:4], "big"), b[4:]
    if not flags & 32:
        sender, b = call(b), b[7:]
    if not flags & 64:
        addressee, b = call(b), b[7:]
    ref = b""
    if flags & 15:
        ref, b = b[:8], b[8:]
    k, n = b[0], int.from_bytes(b[1:3], "big")
    text = unmix(b[3:], k + n, words)
    return dict(kind=flags & 15, number=number, sender=sender, to=addressee, time=time, ref=ref.hex(),
                subject=text[:k].decode(), body=text[k:].decode(), key=key.hex() if key else None, signature=sig.hex())


if __name__ == "__main__":
    if len(sys.argv) < 6:
        sys.exit(__doc__)
    with open(sys.argv[1], "rb") as f, open(sys.argv[2], "rb") as g:
        got = read(g.read(), f.read(), *sys.argv[3:6], key=bytes.fromhex(sys.argv[6]) if len(sys.argv) > 6 else None)
    for name, value in got.items():
        print(f"{name}: {value}")
