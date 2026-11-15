#!/usr/bin/env python3
# INPUT: none (python3 standard library only)
# OUTPUT: icon-1024.png, the source artwork for the Alva.app icon
# POS: Deterministic generator for the placeholder app icon; run only when the artwork should change.
import struct, sys, zlib

N = 1024
RADIUS = 230  # ~22.5% corner radius
MARGIN = 100  # macOS icon grid leaves transparent padding
TOP, BOTTOM = (99, 102, 241), (30, 27, 75)


def inside_round(x, y, lo, hi, r):
    if x < lo or x >= hi or y < lo or y >= hi:
        return False
    cx = min(max(x, lo + r), hi - 1 - r)
    cy = min(max(y, lo + r), hi - 1 - r)
    return (x - cx) ** 2 + (y - cy) ** 2 <= r * r


def inside_tri(px, py, a, b, c):
    def s(p, q, r):
        return (p[0] - r[0]) * (q[1] - r[1]) - (q[0] - r[0]) * (p[1] - r[1])
    p = (px, py)
    d1, d2, d3 = s(p, a, b), s(p, b, c), s(p, c, a)
    return not ((d1 < 0 or d2 < 0 or d3 < 0) and (d1 > 0 or d2 > 0 or d3 > 0))


def letter_a(x, y):
    # Geometric "A": outer triangle minus inner triangle, plus crossbar.
    apex, bl, br = (512, 250), (290, 790), (734, 790)
    if not inside_tri(x, y, apex, bl, br):
        return False
    if not (640 <= y <= 700) and inside_tri(x, y, (512, 440), (400, 790), (624, 790)):
        return False
    return True


def row(y):
    out = bytearray([0])
    for x in range(N):
        if not inside_round(x, y, MARGIN, N - MARGIN, RADIUS):
            out += b"\0\0\0\0"
            continue
        if letter_a(x, y):
            out += b"\xff\xff\xff\xff"
            continue
        t = (y - MARGIN) / (N - 2 * MARGIN)
        out += bytes(int(TOP[i] + (BOTTOM[i] - TOP[i]) * t) for i in range(3)) + b"\xff"
    return bytes(out)


def chunk(tag, data):
    c = struct.pack(">I", len(data)) + tag + data
    return c + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)


raw = b"".join(row(y) for y in range(N))
png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", N, N, 8, 6, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")
open(sys.argv[1] if len(sys.argv) > 1 else "icon-1024.png", "wb").write(png)
