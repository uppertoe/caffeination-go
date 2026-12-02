"""Write internal/menu/testdata/cases.json from the Python app's own menu code.

Run it with the Python app's virtualenv, naming the Python checkout:

    ../coffee-rch/.venv/bin/python -I tools/parity/gen_menu_cases.py ../coffee-rch

The Go tests in internal/menu load the file and require the Go port to give
the same answer for every case: normalize and drink_error over many forms,
format_line over every normalised result and over stored rows that normalize
would not produce, caffeine_parts, the option labels, rules_for_template and
its Jinja tojson rendering, and the Unicode tables that Python's str.strip,
str.split, str.lower and int() rely on.
"""

from __future__ import annotations

import itertools
import json
import os
import random
import subprocess
import sys
import unicodedata
from pathlib import Path

if len(sys.argv) != 2:
    sys.exit("usage: gen_menu_cases.py PATH-TO-PYTHON-CHECKOUT")

SOURCE = Path(sys.argv[1]).resolve()
sys.path.insert(0, str(SOURCE))
os.environ.setdefault("DEBUG", "true")

from jinja2 import Environment  # noqa: E402

from app import drinks, menu  # noqa: E402

OUT = Path(__file__).resolve().parents[2] / "internal" / "menu" / "testdata" / "cases.json"
FALLBACK = "Unknown drink."
MISSING = object()
rng = random.Random(20261202)


# ---------------------------------------------------------------------------
# Values offered for each form field. MISSING leaves the key out of the form.
# ---------------------------------------------------------------------------

BASES = [d.id for d in menu.DRINKS]
BAD_BASES = ["", "LATTE", "Latte", " latte", "latte ", "frappe-mochiatto", "half_caf", "None", MISSING]

TEMPS = [t.value for t in menu.Temp] + ["", "HOT", " hot", "cold", "warm", MISSING]
SIZES = [s.value for s in menu.Size] + ["", "Large", "medium", " small", MISSING]
MILKS = [m.value for m in menu.Milk] + ["", "Oat", "cow", "full cream", MISSING]
STRENGTHS = [s.value for s in menu.Strength] + ["half_caf", "", "Decaf", MISSING]
SWEETENERS = [s.value for s in menu.Sweetener] + ["sugar", "", "One_sugar", MISSING]
LENGTHS = [x.value for x in menu.Length] + ["", "medium", "Long", MISSING]
SHOTS = [
    "1", "2", "3", "0", "-1", "-2", "+1", "+2", " 2 ", "\t2\n", "02", "0002", "2.0", "2.", "1e0",
    "two", "", "1_0", "0_2", "2_", "_2", "0__2", "- 2", "--2", "+-2", "2 2", "٢", "١", "２", "𝟐",
    " 2 ", "　2", "2\u0085", "\x1c2", "2\x1f", "\x002", "2\x00", "٢٠",
    "0" * 4299 + "2", "0" * 4300 + "2", "0" * 4299 + "_2", "0" * 2000 + "_" + "0" * 2300 + "2",
    "99999999999999999999999999", "18446744073709551618", "-0", "+0", "1 ", " 1",
    "²", "₂", "༢", "᠓", "\U000104A2", MISSING,
]
OWN_CUPS = ["1", "on", "true", "True", "TRUE", "yes", "0", "", "off", "false", " 1", "1 ", "On", MISSING]
NOTES = [
    MISSING, "", "   ", "light ice", "  Light Ice  ", "EXTRA Hot Please",
    "x" * 80, "x" * 81, "y" * 100, "x" * 79 + " y", "x" * 79 + "  ", " " + "z" * 80,
    "ΣΑΣ ΟΔΟΣ", "ὈΔΥΣΣΕΎΣ", "Σ", "aΣ", "AΣb", "AΣ.", "A'Σ'", "AΣ́", "AͅΣ", "İstanbul",
    "ǅemal", "ẞtraße", "ﬁne", "Ⅻ", "Ⓐ", "𐐀𐐁", "Ǆ", "ꭰ", "ᏸ", " note　", "\x1fnote\x1c",
    "tab\tinside", "line\nbreak", " sep ", "\u0085nel\u0085", "​zero​",
    "émoji 👍🏽 ok", "a" * 70 + "👍" * 20, "﻿bom", "MiXeD CaSe 123",
]
DRINK_NAMES = [
    MISSING, "", "   ", "Coke", "  Diet   Coke  ", "Diet\tCoke\nZero", "a" * 40, "a" * 41,
    "b" * 60, "a" * 39 + " bc", "a b", "\x1c", "x\x1cy\x1dz\x1ez\x1fw", "a​b",
    "Ὀδυσσεύς", "ΣΣ", "İçecek", "👍" * 45, "　Matcha　Soda　", "   ",
    "Lemon, lime & bitters", "<script>", "Coke\u0085Zero", "Iced   tea",
]


def chosen(values):
    return rng.choice(values)


def build_form(base, fields: dict) -> dict:
    form = {}
    if base is not MISSING:
        form["base_id"] = base
    for k, v in fields.items():
        if v is not MISSING:
            form[k] = v
    return form


AXES = {
    "temp": TEMPS,
    "size": SIZES,
    "milk": MILKS,
    "strength": STRENGTHS,
    "sweetener": SWEETENERS,
    "length": LENGTHS,
    "shots": SHOTS,
    "own_cup": OWN_CUPS,
    "notes": NOTES,
    "drink_name": DRINK_NAMES,
}


def forms():
    """Every form the cases try: each value of each field against every
    base, the product of the menu axes for each drink, and random mixtures."""
    all_bases = BASES + BAD_BASES
    for base in all_bases:
        yield build_form(base, {})
        for key, values in AXES.items():
            for v in values:
                # The very long shot counts only matter where shots do.
                if v is not MISSING and len(v) >= 100 and base not in ("espresso", "latte", ""):
                    continue
                yield build_form(base, {key: v})
    # The full product of the valid values for the axes each drink offers,
    # with the other axes left out.
    for d in menu.DRINKS:
        axes = {"temp": [t.value for t in menu.Temp]}
        if d.sized:
            axes["size"] = [s.value for s in menu.Size]
        if d.milk_policy == menu.MilkPolicy.REQUIRED:
            axes["milk"] = [m.value for m in menu.Milk]
        if d.allows_strength:
            axes["strength"] = [s.value for s in menu.Strength]
        if d.has_length:
            axes["length"] = [x.value for x in menu.Length]
        if d.shot_choices:
            axes["shots"] = ["1", "2", "3"]
        if d.named:
            axes["drink_name"] = ["Coke", ""]
        axes["own_cup"] = ["1", MISSING]
        keys = list(axes)
        for combo in itertools.product(*(axes[k] for k in keys)):
            yield build_form(d.id, dict(zip(keys, combo)))
    # Random mixtures of everything, valid and not, leaving out the very long
    # shot counts, which the cases above already try against every base.
    short = {k: [v for v in values if v is MISSING or len(v) < 100] for k, values in AXES.items()}
    for _ in range(5000):
        base = chosen(BASES) if rng.random() < 0.85 else chosen(BAD_BASES)
        fields = {k: chosen(v) for k, v in short.items() if rng.random() < 0.7}
        yield build_form(base, fields)


LINE_ORDER = drinks.LINE_FIELDS


def line_of(result: dict) -> str:
    return drinks.format_line(*(result[f] for f in LINE_ORDER))


def normalize_cases():
    seen = set()
    out = []
    for form in forms():
        key = json.dumps(form, sort_keys=True)
        if key in seen:
            continue
        seen.add(key)
        result = drinks.normalize(form.get("base_id", ""), form)
        case = {"form": form, "result": result, "error": drinks.drink_error(form, FALLBACK)}
        if result is not None:
            case["line"] = line_of(result)
        out.append(case)
    return out


def format_cases():
    """Stored rows that normalize would not produce: options on drinks they
    do not apply to, retired drinks, odd notes, and unknown option values,
    which Python refuses with a KeyError."""
    values = {
        "base_id": BASES + ["frappe", "", "half_caf"],
        "length": [None, "", "short", "long", "medium"],
        "size": [None, "", "small", "regular", "large", "medium"],
        "temp": ["hot", "extra_hot", "iced", "", "warm"],
        "strength": [s.value for s in menu.Strength],
        "milk": [None, ""] + [m.value for m in menu.Milk],
        "sweetener": ["", "none"] + [s.value for s in menu.Sweetener],
        "notes": [None, "", "Light Ice", "ΣΑΣ ΟΔΟΣ", "İ", "  padded  ", "AΣ'"],
        "shots": [None, 0, 1, 2, 3],
        "own_cup": [False, True],
        "drink_name": [None, "", "Diet Coke", "ΣΑΣ"],
    }
    bad = {"strength": "half_caf", "milk": "cow", "sweetener": "sugar"}
    rows = []
    for base in values["base_id"]:
        for _ in range(120):
            rows.append({f: chosen(values[f]) for f in LINE_ORDER} | {"base_id": base})
    for base in BASES:
        for field, v in bad.items():
            row = {f: chosen(values[f]) for f in LINE_ORDER} | {"base_id": base, field: v}
            rows.append(row)
    out = []
    seen = set()
    for row in rows:
        key = json.dumps(row, sort_keys=True)
        if key in seen:
            continue
        seen.add(key)
        try:
            line = drinks.format_line(*(row[f] for f in LINE_ORDER))
            out.append({"fields": row, "line": line})
        except KeyError as exc:
            out.append({"fields": row, "key_error": exc.args[0]})
    return out


def caffeine_cases():
    out = []
    for base in BASES + ["frappe"]:
        for size in [None, "", "small", "regular", "large", "medium"]:
            for strength in [s.value for s in menu.Strength] + ["half_caf"]:
                for shots in [None, 0, 1, 2, 3]:
                    n, other = menu.caffeine_parts(base, size, strength, shots)
                    mg = menu.estimated_caffeine_mg(base, size, strength, shots)
                    out.append({
                        "base_id": base, "size": size, "strength": strength, "shots": shots,
                        "shots_out": n, "other": other, "mg": mg,
                    })
    return out


def pairs(d: dict) -> list:
    return [[k, v] for k, v in d.items()]


def ranges(codepoints) -> list:
    """Collapse sorted code points into [first, last] pairs."""
    out = []
    for cp in codepoints:
        if out and out[-1][1] == cp - 1:
            out[-1][1] = cp
        else:
            out.append([cp, cp])
    return out


def unicode_tables():
    """Python's view of every code point, for the helpers that stand in for
    str.isspace, str.lower, the final-sigma rule and int()."""
    cps = [cp for cp in range(0x110000) if not 0xD800 <= cp <= 0xDFFF]
    space = [cp for cp in cps if chr(cp).isspace()]
    lower = [[cp, chr(cp).lower()] for cp in cps if chr(cp).lower() != chr(cp)]
    decimal = [[cp, unicodedata.decimal(chr(cp))] for cp in cps if unicodedata.decimal(chr(cp), None) is not None]
    # The final-sigma rule reads two properties that Python does not expose.
    # Probe them: after "A", a case-ignorable character is skipped and a cased
    # one ends the word, so ("A"+c+"Σ") ends in ς when c is either; after Σ,
    # c keeps the sigma final when it is case-ignorable or not cased.
    ignorable, cased = [], []
    for cp in cps:
        c = chr(cp)
        x2 = ("A" + c + "Σ").lower().endswith("ς")
        x3 = ("AΣ" + c).lower()[1] == "ς"
        if x2 and x3:
            ignorable.append(cp)
        elif x2:
            cased.append(cp)
    return {
        "unidata_version": unicodedata.unidata_version,
        "space": ranges(space),
        "lower": lower,
        "decimal": decimal,
        "case_ignorable": ranges(ignorable),
        "cased_not_ignorable": ranges(cased),
    }


def drink_entries():
    return [
        {
            "id": d.id,
            "display": d.display,
            "family": d.family.value,
            "milk_policy": d.milk_policy.value,
            "sized": d.sized,
            "has_length": d.has_length,
            "allows_strength": d.allows_strength,
            "allows_iced": d.allows_iced,
            "allows_extra_hot": d.allows_extra_hot,
            "default_size": d.default_size.value if d.default_size else None,
            "shot_choices": list(d.shot_choices),
            "served_note": d.served_note,
            "named": d.named,
            "allows_sweetener": d.allows_sweetener,
        }
        for d in menu.DRINKS
    ]


def main():
    env = Environment()
    rules = menu.rules_for_template()
    commit = subprocess.run(
        ["git", "-C", str(SOURCE), "rev-parse", "--short", "HEAD"],
        capture_output=True, text=True, check=False,
    ).stdout.strip()
    data = {
        "python": sys.version.split()[0],
        "source_commit": commit,
        "drinks": drink_entries(),
        "labels": {
            "milk": pairs(menu.MILK_LABELS),
            "strength": pairs(menu.STRENGTH_LABELS),
            "sweetener": pairs(menu.SWEETENER_LABELS),
            "temp": pairs(menu.TEMP_LABELS),
            "size": pairs(menu.SIZE_LABELS),
        },
        "enums": {
            "family": [x.value for x in menu.Family],
            "milk_policy": [x.value for x in menu.MilkPolicy],
            "size": [x.value for x in menu.Size],
            "milk": [x.value for x in menu.Milk],
            "strength": [x.value for x in menu.Strength],
            "sweetener": [x.value for x in menu.Sweetener],
            "temp": [x.value for x in menu.Temp],
            "length": [x.value for x in menu.Length],
        },
        "fields": {
            "line": list(drinks.LINE_FIELDS),
            "history": list(drinks.HISTORY_FIELDS),
            "drink_option": list(drinks.DRINK_OPTION_FIELDS),
        },
        "constants": {
            "other_id": menu.OTHER_ID,
            "drink_name_max": drinks.DRINK_NAME_MAX,
            "drink_name_missing": drinks.DRINK_NAME_MISSING,
            "mg_per_shot": menu.MG_PER_SHOT,
            "mg_per_shot_sd": menu.MG_PER_SHOT_SD,
            "mg_per_shot_range": list(menu.MG_PER_SHOT_RANGE),
        },
        "rules": {
            "ordered": pairs(rules),
            "json": json.dumps(rules),
            "tojson": str(env.from_string("{{ rules | tojson }}").render(rules=rules)),
        },
        "fallback": FALLBACK,
        "normalize": normalize_cases(),
        "format": format_cases(),
        "caffeine": caffeine_cases(),
        "unicode": unicode_tables(),
    }
    OUT.parent.mkdir(parents=True, exist_ok=True)
    text = json.dumps(data, ensure_ascii=False, separators=(",", ":"))
    OUT.write_text(text + "\n", encoding="utf-8")
    print(
        f"wrote {OUT} ({len(text.encode()) // 1024} KiB): "
        f"{len(data['normalize'])} normalize, {len(data['format'])} format, "
        f"{len(data['caffeine'])} caffeine cases"
    )


if __name__ == "__main__":
    main()
