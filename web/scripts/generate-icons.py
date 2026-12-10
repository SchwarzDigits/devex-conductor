#!/usr/bin/env python3
"""Zero-dependency Python 3 script to generate dark-steel squircle DXC PNG icons."""

import math
import os
import struct
import zlib

OUT_DIR = os.path.join(os.path.dirname(os.path.dirname(__file__)), "public", "icons")

# Colors (R, G, B) matching web/public/icons/dxc-logo.svg
STEEL_TOP = (27, 51, 68)     # #1b3344
STEEL_MID = (16, 32, 44)     # #10202c
STEEL_BOT = (7, 20, 31)      # #07141f
BEVEL = (41, 76, 102)        # #294c66
MINT_LIGHT = (69, 227, 234)  # #45e3ea
MINT = (0, 195, 205)         # #00c3cd
WHITE = (240, 246, 250)      # #f0f6fa


def lerp(a: float, b: float, t: float) -> float:
    return a + (b - a) * t


def lerp_color(c1: tuple[int, int, int], c2: tuple[int, int, int], t: float) -> tuple[float, float, float]:
    return (lerp(c1[0], c2[0], t), lerp(c1[1], c2[1], t), lerp(c1[2], c2[2], t))


def sdf_squircle(px: float, py: float, cx: float, cy: float, r: float, n: float = 4.0) -> float:
    dx = abs(px - cx)
    dy = abs(py - cy)
    if dx == 0.0 and dy == 0.0:
        return -r
    f = (dx ** n) + (dy ** n) - (r ** n)
    gx = n * (dx ** (n - 1.0))
    gy = n * (dy ** (n - 1.0))
    grad = math.hypot(gx, gy)
    if grad == 0.0:
        return -r
    return f / grad


def sdf_rounded_rect(px: float, py: float, cx: float, cy: float, hw: float, hh: float, r: float) -> float:
    dx = abs(px - cx) - (hw - r)
    dy = abs(py - cy) - (hh - r)
    ox = max(dx, 0.0)
    oy = max(dy, 0.0)
    return math.hypot(ox, oy) + min(max(dx, dy), 0.0) - r


def sdf_segment(px: float, py: float, ax: float, ay: float, bx: float, by: float) -> float:
    pax, pay = px - ax, py - ay
    bax, bay = bx - ax, by - ay
    denom = bax * bax + bay * bay
    h = 0.0 if denom == 0.0 else max(0.0, min(1.0, (pax * bax + pay * bay) / denom))
    return math.hypot(pax - bax * h, pay - bay * h)


def sdf_dxc_d(px: float, py: float) -> float:
    # D in 512x512 space: x: 84..184, y: 180..324, 28px stroke
    stem = sdf_rounded_rect(px, py, 98.0, 252.0, 14.0, 72.0, 0.0)
    top_bar = sdf_segment(px, py, 98.0, 194.0, 132.0, 194.0) - 14.0
    bot_bar = sdf_segment(px, py, 98.0, 310.0, 132.0, 310.0) - 14.0
    # Right elliptical arc: center (132, 252), mid-rx=38, mid-ry=58, half-stroke=14
    ex = (px - 132.0) / 38.0
    ey = (py - 252.0) / 58.0
    if px >= 132.0:
        dist_e = abs(math.hypot(ex, ey) - 1.0) * 47.0 - 14.0
    else:
        dist_e = 1e6
    return min(stem, top_bar, bot_bar, dist_e)


def sdf_dxc_x(px: float, py: float) -> float:
    # X in 512x512 space: x: 204..308 (centered at 256), y: 180..324, 28px stroke
    d1 = sdf_segment(px, py, 219.5, 180.0, 292.5, 324.0) - 14.0
    d2 = sdf_segment(px, py, 292.5, 180.0, 219.5, 324.0) - 14.0
    clip_y = max(180.0 - py, py - 324.0)
    return max(min(d1, d2), clip_y)


def sdf_dxc_c(px: float, py: float) -> float:
    # C in 512x512 space: x: 328..428, y: 180..324, centered at (382, 252), 28px stroke
    ex = (px - 382.0) / 40.0
    ey = (py - 252.0) / 58.0
    ring = abs(math.hypot(ex, ey) - 1.0) * 48.0 - 14.0
    angle = math.atan2(py - 252.0, px - 382.0)
    if abs(angle) < 0.56:
        cap_top = math.hypot(px - (382.0 + 40.0 * math.cos(-0.56)), py - (252.0 + 58.0 * math.sin(-0.56))) - 14.0
        cap_bot = math.hypot(px - (382.0 + 40.0 * math.cos(0.56)), py - (252.0 + 58.0 * math.sin(0.56))) - 14.0
        return min(cap_top, cap_bot)
    return ring


def sample_pixel(u: float, v: float, maskable: bool) -> tuple[float, float, float, float]:
    if maskable:
        # Scale logo into 76% safe zone centered at (256, 256)
        scale = 1.0 / 0.76
        px = (u - 0.5) * 512.0 * scale + 256.0
        py = (v - 0.5) * 512.0 * scale + 256.0
    else:
        px = u * 512.0
        py = v * 512.0

    t_diag = max(0.0, min(1.0, (u + v) * 0.5))
    if t_diag < 0.5:
        steel = lerp_color(STEEL_TOP, STEEL_MID, t_diag * 2.0)
    else:
        steel = lerp_color(STEEL_MID, STEEL_BOT, (t_diag - 0.5) * 2.0)

    mint = lerp_color(MINT_LIGHT, MINT, t_diag)

    if maskable:
        r, g, b = steel
        a = 1.0
    else:
        r, g, b = 0.0, 0.0, 0.0
        a = 0.0

    # Outer squircle: center (256, 256), radius 228, stroke 16
    d_outer = sdf_squircle(px, py, 256.0, 256.0, 228.0)
    if not maskable:
        cov = max(0.0, min(1.0, 0.5 - d_outer * 0.5))
        if cov > 0.0:
            r, g, b = steel
            a = cov

    # Inner clipped gloss & glow
    d_inner_clip = sdf_squircle(px, py, 256.0, 256.0, 220.0)
    if d_inner_clip < 0.0 and a > 0.0:
        # Subtle top-to-mid specular sheen
        if py < 252.0:
            sheen_t = max(0.0, min(1.0, (py - 28.0) / 224.0))
            sheen_alpha = lerp(0.14, 0.0, sheen_t)
            r = lerp(r, 255.0, sheen_alpha)
            g = lerp(g, 255.0, sheen_alpha)
            b = lerp(b, 255.0, sheen_alpha)

        # Subtle radial mint glow behind center monogram
        dist_center = math.hypot(px - 256.0, py - 252.0)
        if dist_center < 180.0:
            glow_alpha = (1.0 - dist_center / 180.0) * 0.16
            r = lerp(r, MINT[0], glow_alpha)
            g = lerp(g, MINT[1], glow_alpha)
            b = lerp(b, MINT[2], glow_alpha)

        # Inner bevel: center (256, 256), radius 212, stroke 4
        d_bevel = abs(sdf_squircle(px, py, 256.0, 256.0, 212.0)) - 2.0
        bev_cov = max(0.0, min(1.0, 0.5 - d_bevel * 0.5)) * 0.9
        if bev_cov > 0.0:
            r = lerp(r, BEVEL[0], bev_cov)
            g = lerp(g, BEVEL[1], bev_cov)
            b = lerp(b, BEVEL[2], bev_cov)

        # Point-symmetric corner ticks: M96 72 H152 and M360 440 H416, stroke=8
        d_tick1 = sdf_segment(px, py, 96.0, 72.0, 152.0, 72.0) - 4.0
        d_tick2 = sdf_segment(px, py, 360.0, 440.0, 416.0, 440.0) - 4.0
        tick_cov = max(0.0, min(1.0, 0.5 - min(d_tick1, d_tick2) * 0.5)) * 0.72
        if tick_cov > 0.0:
            r = lerp(r, MINT[0], tick_cov)
            g = lerp(g, MINT[1], tick_cov)
            b = lerp(b, MINT[2], tick_cov)

    if not maskable:
        # Mint border (stroke 16 -> half 8)
        d_border = abs(d_outer) - 8.0
        b_cov = max(0.0, min(1.0, 0.5 - d_border * 0.5))
        if b_cov > 0.0:
            r = lerp(r, mint[0], b_cov)
            g = lerp(g, mint[1], b_cov)
            b = lerp(b, mint[2], b_cov)
            a = max(a, b_cov)

    # Bottom conductor bar: x=176..336, y=366..376 (center 256, 371, half-size 80x5, rx 5)
    d_bar = sdf_rounded_rect(px, py, 256.0, 371.0, 80.0, 5.0, 5.0)
    bar_cov = max(0.0, min(1.0, 0.5 - d_bar * 0.5)) * 0.9
    if bar_cov > 0.0:
        r = lerp(r, mint[0], bar_cov)
        g = lerp(g, mint[1], bar_cov)
        b = lerp(b, mint[2], bar_cov)

    # DXC letters
    d_d = sdf_dxc_d(px, py)
    d_c = sdf_dxc_c(px, py)
    d_white = min(d_d, d_c)
    w_cov = max(0.0, min(1.0, 0.5 - d_white * 0.5))
    if w_cov > 0.0:
        r = lerp(r, WHITE[0], w_cov)
        g = lerp(g, WHITE[1], w_cov)
        b = lerp(b, WHITE[2], w_cov)

    d_x = sdf_dxc_x(px, py)
    x_cov = max(0.0, min(1.0, 0.5 - d_x * 0.5))
    if x_cov > 0.0:
        r = lerp(r, mint[0], x_cov)
        g = lerp(g, mint[1], x_cov)
        b = lerp(b, mint[2], x_cov)

    return (r, g, b, a)


def write_png(path: str, size: int, maskable: bool = False) -> None:
    ss = 2  # 2x2 supersampling
    rows = bytearray()
    for y in range(size):
        rows.append(0)  # filter type 0
        for x in range(size):
            ar = ag = ab = aa = 0.0
            for sy in range(ss):
                for sx in range(ss):
                    u = (x + (sx + 0.5) / ss) / size
                    v = (y + (sy + 0.5) / ss) / size
                    r, g, b, a = sample_pixel(u, v, maskable)
                    ar += r * a
                    ag += g * a
                    ab += b * a
                    aa += a
            inv = 1.0 / (ss * ss)
            aa *= inv
            if aa > 1e-6:
                rr = int(max(0, min(255, round((ar * inv) / aa))))
                gg = int(max(0, min(255, round((ag * inv) / aa))))
                bb = int(max(0, min(255, round((ab * inv) / aa))))
            else:
                rr = gg = bb = 0
            alpha = int(max(0, min(255, round(aa * 255.0))))
            rows.extend((rr, gg, bb, alpha))

    def chunk(tag: bytes, data: bytes) -> bytes:
        return struct.pack("!I", len(data)) + tag + data + struct.pack("!I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    ihdr = struct.pack("!IIBBBBB", size, size, 8, 6, 0, 0, 0)
    idat = zlib.compress(bytes(rows), level=9)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")

    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        f.write(png)


def main() -> None:
    targets = [
        ("icon-192.png", 192, False),
        ("icon-512.png", 512, False),
        ("icon-maskable-512.png", 512, True),
        ("apple-touch-icon.png", 180, False),
    ]
    for filename, size, maskable in targets:
        out_path = os.path.join(OUT_DIR, filename)
        write_png(out_path, size, maskable)
        print(f"Generated {out_path} ({size}x{size}, maskable={maskable})")


if __name__ == "__main__":
    main()
