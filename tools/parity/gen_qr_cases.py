"""Write the QR parity cases for internal/sharing from segno itself.

Run it with the Python app's virtualenv, naming the Python checkout and the
output file:

    ../coffee-rch/.venv/bin/python -I tools/parity/gen_qr_cases.py ../coffee-rch \
        internal/sharing/testdata/qr_cases.json

Each case records, for one join URL, segno's version, error level, mask, the
matrix rows as strings of 0 and 1, and the inline SVG that app.sharing.qr_svg
renders. The Go tests in internal/sharing require the Go port to produce the
same matrix and the same SVG for every case.

With --tables in place of the output file, the script prints the constant
tables from segno.consts as Go literals for internal/sharing/qr.go.
"""

from __future__ import annotations

import json
import os
import random
import sys
from pathlib import Path

if len(sys.argv) != 3:
    sys.exit("usage: gen_qr_cases.py PATH-TO-PYTHON-CHECKOUT (OUT.json | --tables)")

SOURCE = Path(sys.argv[1]).resolve()
sys.path.insert(0, str(SOURCE))
os.environ.setdefault("DEBUG", "true")

import segno  # noqa: E402
from segno import consts, encoder  # noqa: E402


def go_tables() -> str:
    levels = [("M", consts.ERROR_LEVEL_M), ("L", consts.ERROR_LEVEL_L),
              ("H", consts.ERROR_LEVEL_H), ("Q", consts.ERROR_LEVEL_Q)]
    assert [v for _, v in levels] == [0, 1, 2, 3]
    out = ["// Code generated from segno.consts by tools/parity/gen_qr_cases.py --tables. DO NOT EDIT.", ""]

    out.append("// symbolCapacity[version][error] is the data capacity in bits (version 0 unused).")
    out.append("var symbolCapacity = [41][4]int{")
    out.append("\t{},")
    for v in range(1, 41):
        caps = consts.SYMBOL_CAPACITY[v]
        out.append("\t{" + ", ".join(str(caps[lvl]) for _, lvl in levels) + "},")
    out.append("}")
    out.append("")
    out.append("// microM4CapacityM is SYMBOL_CAPACITY[VERSION_M4][ERROR_LEVEL_M].")
    out.append(f"const microM4CapacityM = {consts.SYMBOL_CAPACITY[consts.VERSION_M4][consts.ERROR_LEVEL_M]}")
    out.append("")

    out.append("// ecc[version][error] lists the block groups (num_blocks, num_total, num_data).")
    out.append("var ecc = [41][4][]ecBlock{")
    out.append("\t{},")
    for v in range(1, 41):
        parts = []
        for _, lvl in levels:
            parts.append("{" + ", ".join(f"{{{e.num_blocks}, {e.num_total}, {e.num_data}}}"
                                         for e in consts.ECC[v][lvl]) + "}")
        out.append("\t{" + ", ".join(parts) + "},")
    out.append("}")
    out.append("")

    out.append("// genPoly[n] is the generator polynomial for n error correction codewords.")
    out.append("var genPoly = map[int][]int{")
    for n in sorted(consts.GEN_POLY):
        out.append(f"\t{n}: {{" + ", ".join(map(str, consts.GEN_POLY[n])) + "},")
    out.append("}")
    out.append("")

    def int_list(name: str, values, typ: str = "int") -> None:
        values = list(values)
        out.append(f"var {name} = [{len(values)}]{typ}{{")
        for i in range(0, len(values), 16):
            out.append("\t" + ", ".join(map(str, values[i:i + 16])) + ",")
        out.append("}")
        out.append("")

    int_list("galoisLog", consts.GALIOS_LOG)
    int_list("galoisExp", consts.GALIOS_EXP)
    int_list("formatInfo", consts.FORMAT_INFO)
    int_list("versionInfo", consts.VERSION_INFO)

    out.append("// alignmentPos[version-2] lists the alignment pattern centres.")
    out.append("var alignmentPos = [][]int{")
    for pos in consts.ALIGNMENT_POS:
        out.append("\t{" + ", ".join(map(str, pos)) + "},")
    out.append("}")
    out.append("")

    cc = consts.CHAR_COUNT_INDICATOR_LENGTH[consts.MODE_BYTE]
    out.append("// byteCharCountBits[range] is CHAR_COUNT_INDICATOR_LENGTH[MODE_BYTE] for the version ranges 1..3.")
    out.append("var byteCharCountBits = [4]int{0, "
               + ", ".join(str(cc[r]) for r in (consts.VERSION_RANGE_01_09,
                                                consts.VERSION_RANGE_10_26,
                                                consts.VERSION_RANGE_27_40)) + "}")
    out.append("")
    out.append(f"const modeByte = {consts.MODE_BYTE}")
    out.append(f"const terminatorLength = {consts.TERMINATOR_LENGTH[None]}")
    return "\n".join(out) + "\n"


if sys.argv[2] == "--tables":
    sys.stdout.write(go_tables())
    sys.exit(0)

from app import sharing  # noqa: E402

OUT = Path(sys.argv[2])
rng = random.Random(20261202)
ALPHABET = sharing.CODE_ALPHABET
LABEL_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789"


def code() -> str:
    return "".join(rng.choice(ALPHABET) for _ in range(sharing.CODE_LENGTH))


def url_of_length(n: int) -> str:
    """A join URL of exactly n characters, with a random scheme, port and host."""
    scheme = rng.choice(["http", "https"])
    port = rng.choice(["", "", f":{rng.randint(1, 65535)}"])
    tail = "/j/" + code()
    fixed = len(scheme) + 3 + len(port) + len(tail)
    room = n - fixed
    if room < 1:
        port = ""
        fixed = len(scheme) + 3 + len(tail)
        room = n - fixed
    if room < 1:
        scheme = "http"
        room = n - (7 + len(tail))
    labels = []
    while room > 0:
        if labels:
            room -= 1  # the dot
        size = min(room, rng.randint(1, 20))
        if size <= 0:
            labels[-1] += rng.choice(LABEL_CHARS)
            break
        label = "".join(rng.choice(LABEL_CHARS) for _ in range(size))
        labels.append(label)
        room -= size
    host = ".".join(labels)
    if not any(c.isalpha() for c in host):
        host = "a" + host[1:]
    url = f"{scheme}://{host}{port}{tail}"
    assert len(url) == n, (n, url)
    return url


urls = [
    "http://caffeine.test/j/BCDFGH",
    "https://caffeine.example.org/j/BCDFGH",
    "http://localhost:8800/j/XYZWVT",
    "http://localhost:8000/j/" + code(),
    "https://coffee.rch.org.au/j/" + code(),
]
for n in [*range(18, 161), *range(162, 301, 3)]:
    urls.append(url_of_length(n))
    if n <= 80:
        urls.append(url_of_length(n))
for n in [330, 400, 500, 650, 850, 1100, 1400, 2330]:
    urls.append(url_of_length(n))

cases = []
for url in urls:
    qr = segno.make(url, error="m")
    assert not qr.is_micro and qr.mode == "byte", url
    code_ = encoder.encode(url, error="m")
    cases.append({
        "url": url,
        "version": qr.version,
        "error": qr.error,
        "mask": qr.mask,
        "matrix": ["".join(str(b) for b in row) for row in code_.matrix],
        "svg": str(sharing.qr_svg.__wrapped__(url)),
    })

OUT.parent.mkdir(parents=True, exist_ok=True)
OUT.write_text(json.dumps(cases, separators=(",", ":")) + "\n")
print(f"wrote {len(cases)} cases to {OUT}")
