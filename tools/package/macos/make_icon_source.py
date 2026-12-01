#!/usr/bin/env python3
# INPUT: none (python3 standard library only)
# OUTPUT: icon-1024.png, the source artwork for the Alva.app icon
# POS: Draws Alva's geometric AI star-core and segmented orbital ring on the macOS tile.
import math
import struct
import sys
import zlib

N = 1024
HALF = 512.0
BODY_HALF = 412.0  # 824x824 icon body inside 1024x1024 macOS grid (100px margin)
SQUIRCLE_EXP = 4.6  # Continuous Apple-style superellipse curvature

# Canonical normalized mark matching apps/hub/desktop/assets/brands/alva.svg:
#   - 4-point geometric intelligence star: R = 0.68, arc center C = 1.18 * R
#   - 4 rounded orbital quarter-arcs: R_ring = 0.78, half-width = 0.095, span [25 deg, 65 deg]
MARK_SCALE = 330.0  # Outer ring radius = (0.78 + 0.095) * 330 = 288.75px inside 412px half-tile
STAR_R = 0.68 * MARK_SCALE
STAR_C = 1.18 * STAR_R
STAR_RC = math.hypot(STAR_C - STAR_R, STAR_C)

RING_R = 0.78 * MARK_SCALE
RING_W = 0.095 * MARK_SCALE
ARC_A0 = math.radians(25.0)
ARC_A1 = math.radians(65.0)
ARC_P0X, ARC_P0Y = RING_R * math.cos(ARC_A0), RING_R * math.sin(ARC_A0)
ARC_P1X, ARC_P1Y = RING_R * math.cos(ARC_A1), RING_R * math.sin(ARC_A1)


def sd_star(dx, dy):
    """Exact Euclidean SDF for the 4-point concave circular-arc AI star."""
    ax = abs(dx)
    ay = abs(dy)
    # Closest point on the 4-circle concave star in the first quadrant:
    # Interior is {ax <= STAR_R, ay <= STAR_R, hypot(ax - STAR_C, ay - STAR_C) >= STAR_RC}.
    # Exact exterior/interior distance near tips vs arc:
    vx = ax - STAR_C
    vy = ay - STAR_C
    dist_c = math.hypot(vx, vy)
    # Check whether the ray from (STAR_C, STAR_C) through (ax, ay) hits the arc segment
    # between (0, STAR_R) and (STAR_R, 0):
    # Arc lies where ax <= STAR_R and ay <= STAR_R; beyond the tip lines, distance is to tip.
    # For exact Euclidean distance everywhere:
    # Angle of (vx, vy) from center (STAR_C, STAR_C):
    # Tip (STAR_R, 0) has vector (STAR_R - STAR_C, -STAR_C)
    # Tip (0, STAR_R) has vector (-STAR_C, STAR_R - STAR_C)
    # Cross products test if (vx, vy) lies in the cone between the two tips:
    # Let u = (STAR_R - STAR_C, -STAR_C), w = (-STAR_C, STAR_R - STAR_C).
    # In first quadrant, (vx, vy) is inside the arc cone iff:
    #   cross(u, v) <= 0 and cross(v, w) <= 0  (since u is closer to -y, w is closer to -x)
    ux, uy = STAR_R - STAR_C, -STAR_C
    wx, wy = -STAR_C, STAR_R - STAR_C
    c1 = ux * vy - uy * vx  # <= 0 when on arc side of tip (STAR_R, 0)
    c2 = vx * wy - vy * wx  # <= 0 when on arc side of tip (0, STAR_R)
    if c1 <= 0.0 and c2 <= 0.0:
        return STAR_RC - dist_c
    # Outside the cone: distance is to the nearest tip
    d_t1 = math.hypot(ax - STAR_R, ay)
    d_t2 = math.hypot(ax, ay - STAR_R)
    return d_t1 if d_t1 < d_t2 else d_t2


def sd_quarter_arcs(dx, dy):
    """Exact Euclidean SDF for the 4 symmetric rounded orbital quarter-arcs."""
    ax = abs(dx)
    ay = abs(dy)
    ang = math.atan2(ay, ax)
    if ARC_A0 <= ang <= ARC_A1:
        return abs(math.hypot(ax, ay) - RING_R) - RING_W
    d0 = math.hypot(ax - ARC_P0X, ay - ARC_P0Y)
    d1 = math.hypot(ax - ARC_P1X, ay - ARC_P1Y)
    return (d0 if d0 < d1 else d1) - RING_W


def sd_squircle(dx, dy, half, exp):
    ax = abs(dx) / half
    ay = abs(dy) / half
    if ax == 0.0 and ay == 0.0:
        return -half
    r = (ax**exp + ay**exp) ** (1.0 / exp)
    gx = ax ** (exp - 1.0) if ax > 0.0 else 0.0
    gy = ay ** (exp - 1.0) if ay > 0.0 else 0.0
    gn = math.hypot(gx, gy)
    if gn < 1e-9:
        return (r - 1.0) * half
    return (r - 1.0) * (r ** (1.0 - exp)) / gn * half


def clamp(v, lo=0.0, hi=1.0):
    return lo if v < lo else (hi if v > hi else v)


def smoothstep(e0, e1, x):
    t = clamp((x - e0) / (e1 - e0))
    return t * t * (3.0 - 2.0 * t)


def lerp(a, b, t):
    return a + (b - a) * t


def render():
    rows = []
    mark_lim = int(RING_R + RING_W + 70.0)

    for y in range(N):
        row = bytearray(N * 4)
        py = y + 0.5
        dy = py - HALF
        in_my = abs(dy) <= mark_lim

        for x in range(N):
            px = x + 0.5
            dx = px - HALF
            dsq = sd_squircle(dx, dy, BODY_HALF, SQUIRCLE_EXP)

            # Soft macOS ambient shadow under tile
            sh_a = 0.0
            if -4.0 < dsq < 90.0:
                d_sh = sd_squircle(dx, dy - 18.0, BODY_HALF - 4.0, SQUIRCLE_EXP)
                sh_a = smoothstep(54.0, -8.0, d_sh) * 0.22

            sq_a = clamp(0.5 - dsq)
            if sq_a <= 0.0 and sh_a <= 0.0:
                continue

            if sq_a > 0.0:
                u = (dx / BODY_HALF + 1.0) * 0.5
                v = (dy / BODY_HALF + 1.0) * 0.5

                # Rich deep-to-luminous Alva indigo-violet gradient
                t_diag = clamp(v * 0.80 + u * 0.20)
                if t_diag < 0.52:
                    k = t_diag / 0.52
                    r = lerp(118.0, 78.0, k)
                    g = lerp(108.0, 66.0, k)
                    b = lerp(250.0, 220.0, k)
                else:
                    k = (t_diag - 0.52) / 0.48
                    r = lerp(78.0, 36.0, k)
                    g = lerp(66.0, 28.0, k)
                    b = lerp(220.0, 140.0, k)

                # Soft intelligent core aura behind the central star
                dist_core = math.hypot(dx, dy) / BODY_HALF
                aura = smoothstep(0.78, 0.0, dist_core) * 0.24
                r = lerp(r, 178.0, aura)
                g = lerp(g, 174.0, aura)
                b = lerp(b, 255.0, aura)

                # Precision macOS inner glass rim (top highlight + lower edge shade)
                if dsq > -18.0:
                    rim_band = smoothstep(-16.0, -2.5, dsq) * (1.0 - smoothstep(-2.0, 0.5, dsq))
                    top_light = clamp(0.72 - v * 0.95)
                    r = lerp(r, 232.0, rim_band * top_light * 0.42)
                    g = lerp(g, 230.0, rim_band * top_light * 0.42)
                    b = lerp(b, 255.0, rim_band * top_light * 0.42)

                    bot_shade = clamp(v * 0.95 - 0.28)
                    shade_k = rim_band * bot_shade * 0.30
                    r *= 1.0 - shade_k
                    g *= 1.0 - shade_k
                    b *= 1.0 - shade_k

                # Geometric AI Star-Core + 4 Orbital Quarter-Arcs
                if in_my and abs(dx) <= mark_lim:
                    d_star = sd_star(dx, dy)
                    d_arcs = sd_quarter_arcs(dx, dy)

                    # Soft elevated shadow onto the indigo tile
                    if d_star > -2.0 and d_arcs > -2.0:
                        d_ss = sd_star(dx - 1.5, dy - 14.0)
                        d_as = sd_quarter_arcs(dx - 1.5, dy - 14.0)
                        d_ms = d_ss if d_ss < d_as else d_as
                        if d_ms < 42.0:
                            g_sh = smoothstep(40.0, -4.0, d_ms) * 0.28
                            r = lerp(r, 14.0, g_sh)
                            g = lerp(g, 10.0, g_sh)
                            b = lerp(b, 58.0, g_sh)

                    # Subtle luminous halo hugging the AI star core
                    if 0.0 < d_star < 68.0:
                        s_glow = smoothstep(64.0, 0.0, d_star) * 0.14
                        r = lerp(r, 210.0, s_glow)
                        g = lerp(g, 216.0, s_glow)
                        b = lerp(b, 255.0, s_glow)

                    # 4 Orbital Quarter-Arcs (luminous cool pearl-lavender)
                    a_arcs = clamp(0.5 - d_arcs)
                    if a_arcs > 0.0:
                        va = clamp((dy + RING_R) / (2.0 * RING_R))
                        ar = lerp(228.0, 192.0, va)
                        ag = lerp(232.0, 202.0, va)
                        ab = lerp(255.0, 252.0, va)
                        r = lerp(r, ar, a_arcs)
                        g = lerp(g, ag, a_arcs)
                        b = lerp(b, ab, a_arcs)

                    # Central 4-Point AI Star (porcelain white with subtle crystalline facet light)
                    a_star = clamp(0.5 - d_star)
                    if a_star > 0.0:
                        vs = clamp((dy + STAR_R) / (2.0 * STAR_R))
                        # Delicate left/right crystalline light split for sculpted intelligence feel
                        facet = smoothstep(-24.0, 24.0, dx + dy * 0.25)
                        sr = lerp(255.0, 232.0, vs * 0.45 + facet * 0.35)
                        sg = lerp(255.0, 236.0, vs * 0.45 + facet * 0.35)
                        sb = lerp(255.0, 255.0, vs * 0.2)
                        r = lerp(r, sr, a_star)
                        g = lerp(g, sg, a_star)
                        b = lerp(b, sb, a_star)

                # Porter-Duff source-over: tile over outer ambient shadow (zero white halo)
                out_a = sq_a + sh_a * (1.0 - sq_a)
                if out_a > 0.0:
                    w_sh = sh_a * (1.0 - sq_a)
                    out_r = (r * sq_a + 18.0 * w_sh) / out_a
                    out_g = (g * sq_a + 14.0 * w_sh) / out_a
                    out_b = (b * sq_a + 54.0 * w_sh) / out_a
                    i = x * 4
                    row[i] = int(clamp(out_r, 0.0, 255.0) + 0.5)
                    row[i + 1] = int(clamp(out_g, 0.0, 255.0) + 0.5)
                    row[i + 2] = int(clamp(out_b, 0.0, 255.0) + 0.5)
                    row[i + 3] = int(clamp(out_a * 255.0, 0.0, 255.0) + 0.5)
            else:
                i = x * 4
                row[i] = 18
                row[i + 1] = 14
                row[i + 2] = 54
                row[i + 3] = int(clamp(sh_a * 255.0, 0.0, 255.0) + 0.5)

        rows.append(b"\x00" + bytes(row))
    return b"".join(rows)


def chunk(tag, data):
    return (
        struct.pack(">I", len(data))
        + tag
        + data
        + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    )


def write_png(path, raw):
    ihdr = struct.pack(">IIBBBBB", N, N, 8, 6, 0, 0, 0)
    png = (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", zlib.compress(raw, 9))
        + chunk(b"IEND", b"")
    )
    with open(path, "wb") as f:
        f.write(png)


if __name__ == "__main__":
    out = sys.argv[1] if len(sys.argv) > 1 else "icon-1024.png"
    write_png(out, render())
