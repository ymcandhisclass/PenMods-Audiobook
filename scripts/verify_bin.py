#!/usr/bin/env python3
"""校验交叉编译出来的 server 是否满足三代词典笔（YDP03X）的运行约束。

纯标准库实现，不依赖 readelf / nm / file（设备与 CI 上都不一定有）。
只解析校验需要的 ELF64 小端结构，不追求成为完整的 ELF 阅读器。

用法：
    python scripts/verify_bin.py server
    python scripts/verify_bin.py server --arch any --max-mb 64
    python scripts/verify_bin.py server --json

检查项：
    1. 是 ELF64 小端可执行文件（拒绝 PE/EXE：那是 --host 的产物，不能推设备）
    2. e_machine == 0xB7（AArch64 / linux/arm64）
    3. 静态链接：没有 PT_INTERP（/lib/ld-linux-aarch64.so.1），没有 DT_NEEDED
    4. 大小在合理范围（默认 ≤48 MiB；设备 /userdisk 分区有限）
    5. 附带信息：是否 strip、是否 Go 构建、段表/程序头概况

退出码：0 全部通过；1 有 FAIL（产物不合格）；2 用法错误 / 文件不存在。
"""

from __future__ import annotations

import argparse
import json
import os
import struct
import sys

# ---- ELF 常量 ----
EM_AARCH64 = 0xB7           # 183
EM_X86_64 = 0x3E            # 62
EM_ARM = 0x28               # 40
ET_EXEC = 2
ET_DYN = 3
PT_LOAD = 1
PT_DYNAMIC = 2
PT_INTERP = 3
SHT_DYNAMIC = 6
SHT_SYMTAB = 2
DT_NULL = 0
DT_NEEDED = 1
DT_STRTAB = 5
DT_SONAME = 14
DT_RPATH = 15
DT_RUNPATH = 29

MACHINE_NAMES = {
    EM_AARCH64: "AArch64 (linux/arm64)",
    EM_X86_64: "x86-64",
    EM_ARM: "ARM (32-bit)",
}


class Report:
    def __init__(self) -> None:
        self.oks: list[str] = []
        self.warns: list[str] = []
        self.fails: list[str] = []
        self.info: dict = {}

    def ok(self, msg: str) -> None:
        self.oks.append(msg)

    def warn(self, msg: str) -> None:
        self.warns.append(msg)

    def fail(self, msg: str) -> None:
        self.fails.append(msg)


def read_cstr(data: bytes, offset: int) -> str:
    if offset < 0 or offset >= len(data):
        return ""
    end = data.find(b"\x00", offset)
    if end < 0:
        end = len(data)
    return data[offset:end].decode("utf-8", "replace")


def vaddr_to_offset(segments: list[dict], vaddr: int) -> int | None:
    for seg in segments:
        if seg["type"] == PT_LOAD and seg["vaddr"] <= vaddr < seg["vaddr"] + seg["filesz"]:
            return vaddr - seg["vaddr"] + seg["offset"]
    return None


def parse(data: bytes) -> dict:
    """只解析 verify 需要的部分，返回结构化字典；结构不合法时抛 ValueError。"""
    out: dict = {
        "segments": [],
        "sections": [],
        "needed": [],
        "interp": "",
        "has_dynamic": False,
        "has_symtab": False,
    }
    if len(data) < 64 or data[:4] != b"\x7fELF":
        raise ValueError("不是 ELF 文件（可能是 --host 编出来的 PE/EXE，或文件为空/损坏）")
    if data[4] != 2:
        raise ValueError(f"不是 64 位 ELF（EI_CLASS={data[4]}，应为 2=ELFCLASS64）")
    if data[5] != 1:
        raise ValueError(f"不是小端 ELF（EI_DATA={data[5]}，应为 1=ELFDATA2LSB）")

    (e_type, e_machine, e_version, e_entry, e_phoff, e_shoff, e_flags, e_ehsize,
     e_phentsize, e_phnum, e_shentsize, e_shnum, e_shstrndx) = struct.unpack_from(
        "<HHIQQQIHHHHHH", data, 16
    )
    out.update({
        "type": e_type, "machine": e_machine, "entry": e_entry,
        "phnum": e_phnum, "shnum": e_shnum, "shstrndx": e_shstrndx,
    })

    for i in range(e_phnum):
        off = e_phoff + i * e_phentsize
        if off + 56 > len(data):
            raise ValueError("程序头表被截断")
        p_type, _flags, p_offset, p_vaddr, _paddr, p_filesz, _memsz, _align = struct.unpack_from(
            "<IIQQQQQQ", data, off
        )
        seg = {"type": p_type, "offset": p_offset, "vaddr": p_vaddr, "filesz": p_filesz}
        out["segments"].append(seg)
        if p_type == PT_INTERP and p_filesz:
            out["interp"] = read_cstr(data, p_offset)
        if p_type == PT_DYNAMIC:
            out["has_dynamic"] = True

    if e_shoff and e_shnum and e_shoff + e_shnum * e_shentsize <= len(data):
        for i in range(e_shnum):
            off = e_shoff + i * e_shentsize
            (name_off, sh_type, _flags, sh_addr, sh_offset, sh_size,
             sh_link, _info, _align, _entsize) = struct.unpack_from("<IIQQQQIIQQ", data, off)
            out["sections"].append({
                "name_off": name_off, "type": sh_type, "offset": sh_offset,
                "size": sh_size, "link": sh_link,
            })
        if e_shstrndx < len(out["sections"]):
            base = out["sections"][e_shstrndx]["offset"]
            for sec in out["sections"]:
                sec["name"] = read_cstr(data, base + sec["name_off"])
        for sec in out["sections"]:
            if sec["type"] == SHT_SYMTAB and sec["size"]:
                out["has_symtab"] = True

    # DT_NEEDED / RUNPATH：优先 .dynamic 段（有段表时），否则走 PT_DYNAMIC
    dyn = next((s for s in out["sections"] if s["type"] == SHT_DYNAMIC), None)
    if dyn:
        entries: list[tuple[int, int]] = []
        off, end = dyn["offset"], min(dyn["offset"] + dyn["size"], len(data))
        while off + 16 <= end:
            tag, val = struct.unpack_from("<qQ", data, off)
            off += 16
            if tag == DT_NULL:
                break
            entries.append((tag, val))
        strtab_base = None
        for tag, val in entries:
            if tag == DT_STRTAB:
                strtab_base = vaddr_to_offset(out["segments"], val)
                break
        if strtab_base is not None:
            for tag, val in entries:
                if tag in (DT_NEEDED, DT_SONAME, DT_RPATH, DT_RUNPATH):
                    text = read_cstr(data, strtab_base + val)
                    if tag == DT_NEEDED:
                        out["needed"].append(text)
                    else:
                        out.setdefault("soname" if tag == DT_SONAME else "runpath", text)
    return out


def looks_like_go(data: bytes) -> bool:
    """Go 二进制带 build info 魔数（\\xff Go buildinf:），strip 后仍在。"""
    return b"\xff Go buildinf:" in data or b"Go build ID:" in data


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(
        description="校验 server 是否为设备可用的 linux/arm64 静态二进制（纯标准库）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    ap.add_argument("path", nargs="?", default="server", help="产物路径（默认: server）")
    ap.add_argument("--arch", choices=("arm64", "any"), default="arm64",
                    help="要求的架构（默认 arm64；any = 只检查是 elf64）")
    ap.add_argument("--max-mb", type=float, default=48.0, help="体积上限 MiB（默认 48）")
    ap.add_argument("--min-kb", type=float, default=256.0, help="体积下限 KiB（默认 256）")
    ap.add_argument("--json", action="store_true", help="输出 JSON（CI 用）")
    ap.add_argument("-q", "--quiet", action="store_true", help="只打印结论")
    args = ap.parse_args(argv)

    path = args.path
    rep = Report()

    if not os.path.exists(path):
        print(f"error: 文件不存在: {path}（先跑 scripts/build.sh）", file=sys.stderr)
        return 2
    if not os.path.isfile(path):
        print(f"error: 不是普通文件: {path}", file=sys.stderr)
        return 2

    size = os.path.getsize(path)
    rep.info["path"] = os.path.abspath(path)
    rep.info["sizeBytes"] = size
    rep.info["sizeMiB"] = round(size / 1048576.0, 2)

    if size == 0:
        rep.fail("文件大小 0 字节（编译失败或推送被截断）")
        elf = None
    else:
        try:
            with open(path, "rb") as fh:
                data = fh.read()
            elf = parse(data)
        except (OSError, ValueError) as exc:
            rep.fail(str(exc))
            elf = None

    if elf is not None:
        rep.info["elf"] = {
            "machine": elf["machine"],
            "type": elf["type"],
            "interp": elf["interp"],
            "needed": elf["needed"],
            "goBinary": looks_like_go(data),
            "stripped": not elf["has_symtab"],
        }

        machine = elf["machine"]
        if args.arch == "arm64":
            if machine == EM_AARCH64:
                rep.ok(f"目标架构 AArch64（e_machine=0x{machine:X}）")
            else:
                rep.fail(
                    f"目标架构不对：e_machine=0x{machine:X} "
                    f"({MACHINE_NAMES.get(machine, '未知')})，应为 0x{EM_AARCH64:X} AArch64"
                    "（检查 GOOS=linux GOARCH=arm64）"
                )
        else:
            rep.ok(f"目标架构 {MACHINE_NAMES.get(machine, hex(machine))}")

        e_type = elf["type"]
        if e_type == ET_EXEC:
            rep.ok("ELF 类型 ET_EXEC（普通可执行文件，可 execve）")
        elif e_type == ET_DYN:
            rep.warn("ELF 类型 ET_DYN（PIE）；设备能跑，但确认没有解释器依赖")
        else:
            rep.fail(f"ELF 类型 e_type={e_type}，不是可执行文件")

        interp = elf["interp"]
        if interp:
            rep.fail(f"存在 PT_INTERP = {interp!r} → 动态链接，设备上缺解释器会直接失败"
                     "（应 CGO_ENABLED=0 全静态）")
        else:
            rep.ok("无 PT_INTERP（静态）")

        needed = elf["needed"]
        if needed:
            rep.fail("存在 DT_NEEDED 动态依赖：" + ", ".join(needed)
                     + " → 不是静态链接（应 CGO_ENABLED=0）")
        else:
            rep.ok("无 DT_NEEDED（静态，不依赖设备 glibc/libpthread）")

        if "runpath" in elf:
            rep.warn(f"带 RUNPATH/RPATH: {elf['runpath']!r}（静态二进制上无意义，建议去掉）")

        if looks_like_go(data):
            rep.ok("产物带 Go build info（确认是 go build 出来的）")
        else:
            rep.warn("没找到 Go build info 魔数（可能是非 Go 产物或被打包工具改写）")

        if elf["has_symtab"]:
            rep.warn("未 strip（含 .symtab）：体积偏大，-ldflags=\"-s -w\" 可去掉符号表")
        else:
            rep.ok("已 strip（无 .symtab）")

    # 体积
    size_mib = size / 1048576.0
    size_kib = size / 1024.0
    if size > 0 and size_mib > args.max_mb:
        rep.fail(f"体积 {size_mib:.1f} MiB 超过上限 {args.max_mb:g} MiB（设备 /userdisk 有限）")
    elif size > 0 and size < args.min_kb:
        rep.fail(f"体积只有 {size_kib:.0f} KiB，小于下限 {args.min_kb:g} KiB（不像完整二进制）")
    elif size > 0:
        rep.ok(f"体积 {size_mib:.2f} MiB（{size} 字节）")

    rep.info["ok"] = not rep.fails

    if args.json:
        print(json.dumps({
            "ok": not rep.fails,
            "oks": rep.oks,
            "warns": rep.warns,
            "fails": rep.fails,
            "info": rep.info,
        }, ensure_ascii=False, indent=2))
    elif args.quiet:
        for line in rep.oks:
            print(f"  ok   {line}")
        for line in rep.warns:
            print(f"  warn {line}")
        for line in rep.fails:
            print(f"  FAIL {line}")
    else:
        print(f"verify_bin: {path}")
        for line in rep.oks:
            print(f"  ok   {line}")
        for line in rep.warns:
            print(f"  warn {line}")
        for line in rep.fails:
            print(f"  FAIL {line}")
        print()
        if rep.fails:
            print(f"FAIL: {len(rep.fails)} 项不合格，产物不能推设备")
        else:
            print("PASS: 产物可用于三代词典笔（linux/arm64 静态）")

    return 1 if rep.fails else 0


if __name__ == "__main__":
    sys.exit(main())
