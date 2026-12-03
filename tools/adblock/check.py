"""Checks the app's class names and ids against the generic element-hiding
rules in the filter lists that ad blockers commonly enable.

uBlock Origin's social-widget and annoyance lists hide, on every site,
elements whose class looks like a social "share" widget (.share-head,
.share-bar, .share-message and thousands more). Such a rule once hid the
sharing panel's header, and with it the Stop sharing confirmation, for
anyone with those lists on. Run this after adding or renaming a class:

    python3 tools/adblock/check.py

It exits non-zero and names each clash. Only whole-name rules (##.name,
###name) are checked, which is where every clash so far has come from.
"""
from __future__ import annotations

import glob
import re
import sys
import urllib.request

LISTS = [
    "https://ublockorigin.github.io/uAssets/filters/filters.min.txt",
    "https://ublockorigin.github.io/uAssets/filters/annoyances.min.txt",
    "https://ublockorigin.github.io/uAssets/thirdparties/easylist.txt",
    "https://ublockorigin.github.io/uAssets/thirdparties/easyprivacy.txt",
    "https://secure.fanboy.co.nz/fanboy-social.txt",
    "https://secure.fanboy.co.nz/fanboy-annoyance.txt",
]


def generic_rules() -> dict[str, set[str]]:
    rules: dict[str, set[str]] = {}
    for url in LISTS:
        name = url.rsplit("/", 1)[-1]
        req = urllib.request.Request(url, headers={"User-Agent": "filter-list-check"})
        with urllib.request.urlopen(req, timeout=60) as r:
            text = r.read().decode("utf-8", "ignore")
        for line in text.splitlines():
            line = line.strip()
            if not line.startswith("##") or line.startswith("##+js"):
                continue
            for part in line[2:].split(","):
                part = part.strip()
                if re.fullmatch(r"[.#][\w-]+", part):
                    rules.setdefault(part, set()).add(name)
    return rules


def app_names() -> set[str]:
    src = ""
    for f in glob.glob("internal/web/templates/*.html") + glob.glob("internal/web/static/js/*.js"):
        src += open(f, encoding="utf-8").read()
    names: set[str] = set()
    for m in re.finditer(r'class="([^"]*)"', src):
        body = m.group(1)
        for c in re.sub(r"\{\{.*?\}\}", " ", body).split():
            names.add("." + c)
        for c in re.findall(r"\}\}\s*([a-z][\w-]+)", body):
            names.add("." + c)
    for m in re.finditer(r'\bid="([^"{]*)"', src):
        names.add("#" + m.group(1))
    for m in re.finditer(r'classList\.(?:add|toggle|remove)\("([\w-]+)"', src):
        names.add("." + m.group(1))
    return names


def main() -> int:
    rules = generic_rules()
    clashes = sorted(n for n in app_names() if n in rules)
    for n in clashes:
        print(f"{n} is hidden by {', '.join(sorted(rules[n]))}")
    if clashes:
        print("Rename these: an ad blocker hides them on every site.", file=sys.stderr)
        return 1
    print(f"No clashes with {len(rules)} generic hiding rules.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
