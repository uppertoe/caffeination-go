"""Run the Python app and the Go app side by side on copies of one database,
and compare what they answer.

    <py>/.venv/bin/python -I tools/parity/parity.py --py <python-repo> --db fixture.db pages
    <py>/.venv/bin/python -I tools/parity/parity.py --py <python-repo> --db fixture.db scenarios [name ...]

Each app gets its own copy of the database. A person is a Python coffee_id
cookie, signed with a test SECRET_KEY that both apps are given (the Go app as
LEGACY_SECRET_KEY), so both serve the same person. Requests carry the headers
Caddy adds for the hospital network (Remote-Roles: user), which the Go app's
gated routes need and the Python app ignores.

pages      fetches every check in checks.py's PAGES, as each person it names,
           from both apps at once, and compares the status, the HX-* headers,
           the visible text exactly and the HTML structure.
scenarios  replays each sequence in checks.py's SCENARIOS against both apps,
           each on a fresh copy of the database, compares every response as
           above, and then the two databases, with the ids the apps made at
           random matched up in order and times left out.

Exit status 1 when anything differs. Normalisation, applied to both sides:
- the attributes the CSP rules change are dropped: x-*, :*, @*, hx-on*,
  style, nonce and data-*;
- <script> and <style> are dropped, and the Go app's site footer;
- an asset URL becomes its file name, without folder or version;
- class tokens are sorted, and whitespace is collapsed.
"""
from __future__ import annotations

import argparse
import difflib
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from html.parser import HTMLParser
from http.cookiejar import CookieJar

HERE = os.path.dirname(os.path.abspath(__file__))
GO_REPO = os.path.dirname(os.path.dirname(HERE))
SECRET = "parity-secret-key-that-is-long-enough-0123456789"
# PARITY_PORTS="8811 8812" moves the two apps, so that two runs can share a machine.
PY_PORT, GO_PORT = (int(p) for p in os.environ.get("PARITY_PORTS", "8801 8802").split())

# ---------------------------------------------------------------- normalising

DROP_ATTR = re.compile(r"^(x-|:|@|hx-on|data-|on[a-z]+$)|^(style|nonce)$")
ASSET = re.compile(r"^/(?:static|assets|brand)/(?:.*/)?([^/?]+)(?:\?.*)?$")
SKIP = {"script", "style"}
VOID = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"}


def ws(s: str) -> str:
    return " ".join(s.split())


class Normaliser(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.text: list[str] = []
        self.tags: list[str] = []
        self.skip = 0  # depth inside a skipped element
        self.skip_tag: list[str] = []

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if self.skip:
            if tag not in VOID:
                self.skip_tag.append(tag)
            return
        if tag in SKIP or (tag == "footer" and "site-footer" in (a.get("class") or "")):
            self.skip = 1
            self.skip_tag = [tag]
            return
        keep = []
        for name, value in attrs:
            if DROP_ATTR.search(name):
                continue
            value = ws(value or "")
            if name == "class":
                value = " ".join(sorted(value.split()))
            if a.get("name") == "htmx-config" and name == "content":
                value = "HTMX-CONFIG"  # the Go app adds the template's security settings
            m = ASSET.match(value)
            if m:
                value = "ASSET:" + m.group(1)
            keep.append(f"{name}={value!r}")
        self.tags.append(f"<{tag} {' '.join(sorted(keep))}>")

    def handle_startendtag(self, tag, attrs):
        self.handle_starttag(tag, attrs)
        if self.skip and self.skip_tag and self.skip_tag[-1] == tag and tag not in VOID:
            self.handle_endtag(tag)

    def handle_endtag(self, tag):
        if self.skip:
            if self.skip_tag and self.skip_tag[-1] == tag:
                self.skip_tag.pop()
            if not self.skip_tag:
                self.skip = 0
            return
        if tag not in VOID:
            self.tags.append(f"</{tag}>")

    def handle_data(self, data):
        if self.skip:
            return
        t = ws(data)
        if t:
            self.text.append(t)


def normalise(html: str) -> tuple[list[str], list[str]]:
    n = Normaliser()
    n.feed(html)
    n.close()
    return n.text, n.tags


# ---------------------------------------------------------------- the two apps


def legacy_cookie(user_id: str) -> str:
    from itsdangerous import URLSafeSerializer

    return URLSafeSerializer(SECRET, salt="identity").dumps(user_id)


class App:
    def __init__(self, name: str, port: int, db: str):
        self.name, self.port, self.db = name, port, db
        self.base = f"http://127.0.0.1:{port}"
        self.proc: subprocess.Popen | None = None
        self.log = open(db + f".{name}.log", "w")

    def start(self, py_repo: str):
        env = dict(os.environ)
        if self.name == "python":
            env.update(DATABASE_URL=f"sqlite:///{self.db}", SECRET_KEY=SECRET, DEBUG="false",
                       WARM_ON_STARTUP="false", APP_NAME="caffeine@RCH")
            cmd = [os.path.join(py_repo, ".venv/bin/uvicorn"), "app.main:app", "--host", "127.0.0.1",
                   "--port", str(self.port)]
            cwd = py_repo
        else:
            env.update(SQLITE_PATH=self.db, SNAPSHOT_PATH=self.db + ".snapshot", PUBLIC_URL=self.base,
                       LISTEN_ADDR=f"127.0.0.1:{self.port}", LEGACY_SECRET_KEY=SECRET,
                       DEVICE_KEY="parity-device-key-0123456789abcdef", APP_NAME="caffeine@RCH")
            cmd = [os.path.join(GO_REPO, "bin", "caffeine-parity")]
            cwd = GO_REPO
        self.proc = subprocess.Popen(cmd, cwd=cwd, env=env, stdout=self.log, stderr=subprocess.STDOUT)
        for _ in range(150):
            try:
                urllib.request.urlopen(self.base + "/healthz", timeout=1)
                return
            except Exception:
                time.sleep(0.1)
        raise SystemExit(f"{self.name} did not start; see {self.log.name}")

    def stop(self):
        if self.proc:
            self.proc.terminate()
            self.proc.wait(timeout=10)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


class Client:
    """One person's browser on one app."""

    def __init__(self, app: App, user_id: str | None):
        self.app = app
        self.jar = CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())
        self.cookie = legacy_cookie(user_id) if user_id else None

    def send(self, method: str, path: str, form: dict | None = None, headers: dict | None = None):
        data = None
        h = {"Remote-Roles": "user", **(headers or {})}
        if method != "GET":
            h["Origin"] = self.app.base
            data = urllib.parse.urlencode(form or {}, doseq=True).encode()
            h["Content-Type"] = "application/x-www-form-urlencoded"
        req = urllib.request.Request(self.app.base + path, data=data, method=method, headers=h)
        if self.cookie and not any(c.name in ("coffee", "__Host-coffee") for c in self.jar):
            # Until the Go app rewrites it, the device carries the Python cookie.
            req.add_header("Cookie", "coffee_id=" + self.cookie)
        try:
            r = self.opener.open(req, timeout=30)
            status, body, hdrs = r.status, r.read(), r.headers
        except urllib.error.HTTPError as e:
            status, body, hdrs = e.code, e.read(), e.headers
        hx = {k: v for k, v in hdrs.items() if k.lower().startswith("hx-")}
        if "Location" in hdrs:
            hx["Location"] = hdrs["Location"]
        return status, body.decode("utf-8", "replace"), hx


# ---------------------------------------------------------------- comparing


def compare(label: str, a, b) -> list[str]:
    """a and b are (status, body, headers) from Python and Go."""
    problems = []
    if a[0] != b[0]:
        problems.append(f"status {a[0]} (python) != {b[0]} (go)")
    if a[2] != b[2]:
        problems.append(f"headers {a[2]} (python) != {b[2]} (go)")
    ta, sa = normalise(a[1])
    tb, sb = normalise(b[1])
    if ta != tb:
        diff = "\n".join(list(difflib.unified_diff(ta, tb, "python", "go", lineterm="", n=1))[:40])
        problems.append("text differs:\n" + diff)
    ratio = difflib.SequenceMatcher(None, sa, sb, autojunk=False).ratio() if sa or sb else 1.0
    if ratio < 1.0:
        diff = "\n".join(list(difflib.unified_diff(sa, sb, "python", "go", lineterm="", n=0))[:30])
        problems.append(f"structure {ratio:.3f}:\n" + diff)
    return problems


def report(label: str, problems: list[str]) -> bool:
    if problems:
        print(f"DIFF {label}")
        for p in problems:
            print("   " + p.replace("\n", "\n   "))
        return False
    print(f"same {label}")
    return True


# ---------------------------------------------------------------- the database


def dump(db: str) -> dict:
    """Every table, rows sorted, times dropped, as comparable values."""
    con = sqlite3.connect(db)
    out = {}
    for (table,) in con.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' "
                                "AND name != 'kit_migrations' ORDER BY name"):
        cur = con.execute(f'SELECT * FROM "{table}"')
        cols = [d[0] for d in cur.description]
        rows = []
        for r in cur.fetchall():
            row = {}
            for c, v in zip(cols, r):
                if c.endswith("_at") or c in ("placed_at",):
                    v = "<time>" if v is not None else None
                row[c] = v
            rows.append(row)
        out[table] = rows
    con.close()
    return out


def match_ids(before: dict, a: dict, b: dict) -> dict:
    """Map each user id the Go app made to the one Python made in its place,
    by the order of their names, so the two databases can be compared."""
    old = {u["id"] for u in before.get("user", [])}
    new_a = [u for u in a.get("user", []) if u["id"] not in old]
    new_b = [u for u in b.get("user", []) if u["id"] not in old]
    key = lambda u: (u.get("display_name") or "", u.get("created_by") or "")  # noqa: E731
    return {ub["id"]: ua["id"] for ua, ub in zip(sorted(new_a, key=key), sorted(new_b, key=key))}


def remap(d: dict, ids: dict) -> dict:
    def fix(v):
        return ids.get(v, v) if isinstance(v, str) else v

    return {t: sorted((json.dumps({k: fix(v) for k, v in r.items()}, sort_keys=True) for r in rows))
            for t, rows in d.items()}


# ---------------------------------------------------------------- running


def build_go():
    os.makedirs(os.path.join(GO_REPO, "bin"), exist_ok=True)
    subprocess.run(["go", "build", "-o", "bin/caffeine-parity", "./cmd/server"], cwd=GO_REPO, check=True)


def started(py_repo: str, db: str):
    work = tempfile.mkdtemp(prefix="parity-")
    apps = []
    for name, port in (("python", PY_PORT), ("go", GO_PORT)):
        copy = os.path.join(work, f"{name}.db")
        shutil.copy(db, copy)
        app = App(name, port, copy)
        app.start(py_repo)
        apps.append(app)
    return work, apps


def run_pages(py_repo: str, db: str, only: list[str]) -> bool:
    sys.path.insert(0, HERE)
    import checks

    work, (py, go) = started(py_repo, db)
    ok = True
    try:
        people = checks.people(db)
        for check in checks.PAGES:
            # A name given matches every check whose name starts with it.
            if only and not any(check["name"].startswith(o) for o in only):
                continue
            for who in check.get("as", ["everyone"]):
                for uid, label in people.get(who, [(None, "a new visitor")]):
                    path = check["path"].format(**checks.ids(db, uid))
                    with ThreadPoolExecutor(2) as ex:
                        fa = ex.submit(Client(py, uid).send, "GET", path, None, check.get("headers"))
                        fb = ex.submit(Client(go, uid).send, "GET", path, None, check.get("headers"))
                        a, b = fa.result(), fb.result()
                    ok &= report(f"{check['name']} {path} as {label}", compare(path, a, b))
    finally:
        py.stop()
        go.stop()
        shutil.rmtree(work, ignore_errors=True)
    return ok


def run_scenarios(py_repo: str, db: str, only: list[str]) -> bool:
    sys.path.insert(0, HERE)
    import checks

    ok = True
    before = dump(db)
    for sc in checks.SCENARIOS:
        if only and sc["name"] not in only:
            continue
        work, (py, go) = started(py_repo, db)
        try:
            uid = checks.person(db, sc.get("as", "a roster person"))
            ca, cb = Client(py, uid), Client(go, uid)
            for i, step in enumerate(sc["steps"]):
                method, path = step[0], step[1].format(**checks.ids(db, uid))
                form = step[2] if len(step) > 2 else None
                headers = step[3] if len(step) > 3 else None
                a = ca.send(method, path, form, headers)
                b = cb.send(method, path, form, headers)
                ok &= report(f"{sc['name']} step {i + 1}: {method} {path}", compare(path, a, b))
            da, db_ = dump(py.db), dump(go.db)
            ids = match_ids(before, da, db_)
            ra, rb = remap(da, {}), remap(db_, ids)
            probs = []
            for t in sorted(set(ra) | set(rb)):
                if ra.get(t) != rb.get(t):
                    diff = "\n".join(list(difflib.unified_diff(ra.get(t, []), rb.get(t, []), "python", "go",
                                                               lineterm="", n=0))[:20])
                    probs.append(f"table {t} differs:\n{diff}")
            ok &= report(f"{sc['name']}: the database afterwards", probs)
        finally:
            py.stop()
            go.stop()
            shutil.rmtree(work, ignore_errors=True)
    return ok


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--py", required=True, help="the Python app's repository")
    ap.add_argument("--db", required=True, help="the database to copy for each app")
    ap.add_argument("what", choices=["pages", "scenarios"])
    ap.add_argument("only", nargs="*", help="names of checks or scenarios to run")
    args = ap.parse_args()
    sys.path.insert(0, args.py)
    build_go()
    run = run_pages if args.what == "pages" else run_scenarios
    sys.exit(0 if run(os.path.abspath(args.py), os.path.abspath(args.db), args.only) else 1)


if __name__ == "__main__":
    main()
