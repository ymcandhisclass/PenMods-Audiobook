#!/usr/bin/env python3
"""生成插件图标 icon.png —— 纯标准库（zlib + struct 手写 PNG），不需要 PIL。

   python scripts/make_icon.py                # 写仓库根 icon.png（96×96）
   python scripts/make_icon.py --out x.png --size 96

造型：深色圆角底 + 一本书（蓝 #00A1D6）+ 一副耳机（粉 #FB7299）+ 三道声波（蓝）。
全部用解析式几何（圆角矩形 / 圆环 / 多边形 / 线段距离）在 4×4 超采样下光栅化，
所以边缘自带抗锯齿；不用任何图形库。

产物契约：96×96 RGBA、8bit、非隔行（宿主插件列表按 1:1 显示，尺寸别乱改）。
"""

from __future__ import annotations

import argparse
import hashlib
import math
import os
import struct
import sys
import zlib

SS = 4  # 超采样倍数（96 * 4 = 384）

# ---- 配色 ----
ACCENT_BLUE = (0x00, 0xA1, 0xD6)      # 主色
ACCENT_PINK = (0xFB, 0x72, 0x99)      # 强调色
PINK_DARK = (0xDB, 0x56, 0x7C)
PAPER = (0xE9, 0xF4, 0xFA)
BG_TOP = (0x17, 0x1C, 0x25)
BG_BOTTOM = (0x0D, 0x10, 0x16)


# ---------------------------------------------------------------- 几何原语
def clamp01(v: float) -> float:
    return 0.0 if v < 0.0 else (1.0 if v > 1.0 else v)


def in_rounded_rect(x: float, y: float, x0: float, y0: float, x1: float, y1: float, r: float) -> bool:
    """点是否落在圆角矩形内（r 会被夹到半宽/半高）。"""
    cx = min(max(x, x0 + r), x1 - r)
    cy = min(max(y, y0 + r), y1 - r)
    if x0 <= x <= x1 and y0 <= y <= y1:
        if x0 + r <= x <= x1 - r or y0 + r <= y <= y1 - r:
            return True
        return (x - cx) ** 2 + (y - cy) ** 2 <= r * r
    return False


def dist_to_segment(px: float, py: float, ax: float, ay: float, bx: float, by: float) -> float:
    vx, vy = bx - ax, by - ay
    wx, wy = px - ax, py - ay
    denom = vx * vx + vy * vy
    t = 0.0 if denom == 0 else clamp01((wx * vx + wy * vy) / denom)
    dx, dy = px - (ax + t * vx), py - (ay + t * vy)
    return math.hypot(dx, dy)


def in_polygon(px: float, py: float, pts: list[tuple[float, float]]) -> bool:
    """奇偶规则多边形填充。"""
    inside = False
    n = len(pts)
    j = n - 1
    for i in range(n):
        xi, yi = pts[i]
        xj, yj = pts[j]
        if (yi > py) != (yj > py):
            x_cross = (xj - xi) * (py - yi) / (yj - yi) + xi
            if px < x_cross:
                inside = not inside
        j = i
    return inside


def in_arc_ring(px: float, py: float, cx: float, cy: float, r_in: float, r_out: float,
                a0_deg: float, a1_deg: float) -> bool:
    """圆环扇形（y 向上为正的数学角度，90° = 正上方）。"""
    dx, dy = px - cx, cy - py
    d = math.hypot(dx, dy)
    if d < r_in or d > r_out:
        return False
    ang = math.degrees(math.atan2(dy, dx))
    return a0_deg <= ang <= a1_deg


def in_disc(px: float, py: float, cx: float, cy: float, r: float) -> bool:
    return (px - cx) ** 2 + (py - cy) ** 2 <= r * r


# ---------------------------------------------------------------- 图层
class Layer:
    """一个不透明图层：hit() 判定成员，color() 给颜色（支持 alpha 混合）。"""

    def __init__(self, name: str, hit, color, alpha: float = 1.0) -> None:
        self.name = name
        self.hit = hit
        self.color = color
        self.alpha = alpha


def build_layers(size: int) -> list[Layer]:
    """按 96 网格设计，再按 size/96 缩放。"""
    k = size / 96.0

    def s(*vals: float) -> tuple[float, ...]:
        return tuple(v * k for v in vals)

    layers: list[Layer] = []

    # 背景：圆角 + 轻微纵向渐变（每行颜色不同，用 fill 函数式图层处理不了，
    # 所以单独留给 sample_color 的底色）
    # 声波：三道弧，从耳机头顶向外扩散（越远越淡）
    for r_out, thickness, alpha in ((45.0, 2.2, 0.45), (40.0, 2.4, 0.65), (35.0, 2.6, 0.85)):
        r_in = r_out - thickness
        ri, ro = r_in * k, r_out * k
        cx, cy = 48.0 * k, 46.0 * k
        layers.append(Layer(
            f"wave-{r_out:.0f}",
            lambda x, y, cx=cx, cy=cy, ri=ri, ro=ro: in_arc_ring(x, y, cx, cy, ri, ro, 40.0, 140.0),
            ACCENT_BLUE, alpha,
        ))

    # 耳机头梁：上半圆环
    r_in, r_out = 18.0 * k, 26.0 * k
    cx, cy = 48.0 * k, 46.0 * k
    layers.append(Layer(
        "headband",
        lambda x, y: in_arc_ring(x, y, cx, cy, r_in, r_out, 0.0, 180.0),
        ACCENT_PINK,
    ))

    # 耳机罩：左右两个圆角矩形
    for x0, x1 in ((14.0, 30.0), (66.0, 82.0)):
        a = s(x0, 46.0, x1, 68.0, 7.0)
        layers.append(Layer(
            f"earcup-{x0:.0f}",
            lambda x, y, a=a: in_rounded_rect(x, y, *a),
            ACCENT_PINK,
        ))
        b = s(x0 + 3.5, 50.0, x1 - 3.5, 64.0, 4.5)
        layers.append(Layer(
            f"earcup-inner-{x0:.0f}",
            lambda x, y, b=b: in_rounded_rect(x, y, *b),
            PINK_DARK,
        ))

    # 打开的书：左右两页 + 书脊
    left_page = [(45.0, 66.0), (20.0, 72.0), (20.0, 89.0), (45.0, 83.0)]
    right_page = [(51.0, 66.0), (76.0, 72.0), (76.0, 89.0), (51.0, 83.0)]
    layers.append(Layer("page-left",
                        lambda x, y: in_polygon(x, y, [(px * k, py * k) for px, py in left_page]),
                        PAPER))
    layers.append(Layer("page-right",
                        lambda x, y: in_polygon(x, y, [(px * k, py * k) for px, py in right_page]),
                        PAPER))
    spine = [(45.0, 66.0), (51.0, 66.0), (51.0, 83.0), (45.0, 83.0)]
    layers.append(Layer("spine",
                        lambda x, y: in_polygon(x, y, [(px * k, py * k) for px, py in spine]),
                        ACCENT_BLUE))

    # 书页上的两行“文字”，平行于页面上沿
    def page_lines(sign: float) -> list[Layer]:
        out: list[Layer] = []
        # sign=+1 右页（从书脊向右），-1 左页
        for idx, (t0, t1, dy) in enumerate(((0.22, 0.78, 5.0), (0.28, 0.72, 9.5))):
            def mk(t0=t0, t1=t1, dy=dy):
                def hit(x: float, y: float) -> bool:
                    def pt(t: float) -> tuple[float, float]:
                        bx = 48.0 + sign * (3.0 + 25.0 * t)
                        by = 66.0 + 6.0 * t + dy
                        return bx * k, by * k
                    ax, ay = pt(t0)
                    bx, by = pt(t1)
                    return dist_to_segment(x, y, ax, ay, bx, by) <= 1.7 * k
                return hit
            out.append(Layer(f"line-{sign:+.0f}-{idx}", mk(), ACCENT_BLUE, 0.55))
        return out

    layers.extend(page_lines(-1.0))
    layers.extend(page_lines(+1.0))
    return layers


# ---------------------------------------------------------------- 光栅化
def sample_color(x: float, y: float, layers: list[Layer], size: int) -> tuple[int, int, int]:
    # 底色：圆角矩形 + 纵向渐变（越靠下越暗）
    k = size / 96.0
    if not in_rounded_rect(x, y, 0.0, 0.0, size, size, 22.0 * k):
        return (0, 0, 0)
    t = clamp01(y / size)
    r = BG_TOP[0] + (BG_BOTTOM[0] - BG_TOP[0]) * t
    g = BG_TOP[1] + (BG_BOTTOM[1] - BG_TOP[1]) * t
    b = BG_TOP[2] + (BG_BOTTOM[2] - BG_TOP[2]) * t
    col = [r, g, b]
    for layer in layers:
        if not layer.hit(x, y):
            continue
        if layer.alpha >= 0.999:
            col = [float(c) for c in layer.color]
        else:
            a = layer.alpha
            col = [col[i] + (layer.color[i] - col[i]) * a for i in range(3)]
    return (int(round(col[0])), int(round(col[1])), int(round(col[2])))


def render(size: int) -> bytes:
    layers = build_layers(size)
    big = size * SS
    # 4×4 超采样：每个像素 16 个子样本，按 alpha 合成后取平均
    # 先按子样本桶求和（RGBA），最后 /16 得到抗锯齿像素
    sum_r = [0] * (size * size)
    sum_g = [0] * (size * size)
    sum_b = [0] * (size * size)
    sum_a = [0] * (size * size)
    step = 1.0 / SS
    for py in range(big):
        y = (py + 0.5) * step
        row_base = (py // SS) * size
        for px in range(big):
            x = (px + 0.5) * step
            r, g, b = sample_color(x, y, layers, size)
            a = 255 if (r or g or b) else 0
            i = row_base + (px // SS)
            sum_r[i] += r
            sum_g[i] += g
            sum_b[i] += b
            sum_a[i] += a

    n = SS * SS
    out = bytearray(size * size * 4)
    for i in range(size * size):
        out[i * 4 + 0] = sum_r[i] // n
        out[i * 4 + 1] = sum_g[i] // n
        out[i * 4 + 2] = sum_b[i] // n
        out[i * 4 + 3] = sum_a[i] // n
    return bytes(out)


# ---------------------------------------------------------------- PNG 编码
def png_chunk(tag: bytes, payload: bytes) -> bytes:
    return (struct.pack(">I", len(payload)) + tag + payload
            + struct.pack(">I", zlib.crc32(tag + payload) & 0xFFFFFFFF))


def write_png(path: str, size: int, rgba: bytes) -> None:
    raw = bytearray()
    stride = size * 4
    for y in range(size):
        raw.append(0)  # filter type 0 (None)
        raw += rgba[y * stride:(y + 1) * stride]
    ihdr = struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)  # 8bit, RGBA, 非隔行
    png = (b"\x89PNG\r\n\x1a\n"
           + png_chunk(b"IHDR", ihdr)
           + png_chunk(b"IDAT", zlib.compress(bytes(raw), 9))
           + png_chunk(b"IEND", b""))
    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    with open(path, "wb") as fh:
        fh.write(png)


def inspect_png(path: str) -> dict:
    """读回 IHDR 自检（不引入第三方库）。"""
    with open(path, "rb") as fh:
        data = fh.read()
    if data[:8] != b"\x89PNG\r\n\x1a\n" or len(data) < 33:
        raise ValueError("写出来的文件不是合法 PNG")
    w, h, depth, ctype, comp, filt, interlace = struct.unpack(">IIBBBBB", data[16:29])
    return {
        "width": w, "height": h, "bitDepth": depth, "colorType": ctype,
        "compression": comp, "filter": filt, "interlace": interlace,
        "bytes": len(data),
        "sha256": hashlib.sha256(data).hexdigest(),
    }


def main(argv: list[str] | None = None) -> int:
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    ap = argparse.ArgumentParser(description="生成 96×96 插件图标（纯标准库）")
    ap.add_argument("--out", default=os.path.join(root, "icon.png"),
                    help="输出路径（默认: <仓库根>/icon.png）")
    ap.add_argument("--size", type=int, default=96, help="边长像素（默认 96）")
    args = ap.parse_args(argv)

    if args.size < 32 or args.size > 512:
        print(f"error: --size {args.size} 不合理（32..512）", file=sys.stderr)
        return 2

    rgba = render(args.size)
    write_png(args.out, args.size, rgba)
    info = inspect_png(args.out)
    print(f"icon: {args.out}")
    print(f"  {info['width']}×{info['height']} RGBA {info['bitDepth']}bit "
          f"interlace={info['interlace']} {info['bytes']} 字节")
    print(f"  sha256 {info['sha256']}")
    if info["width"] != args.size or info["height"] != args.size:
        print("error: 尺寸与预期不符", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
