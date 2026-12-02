"""What tools/parity/parity.py compares. Each area of the port adds its pages
and scenarios here, under its own heading, and nowhere else.

A page check is a dict:
    name     a short name, to run it alone (parity.py ... pages <name>)
    path     the path, which may use {uid}, {order_id}, {code}, {made}, {other}
    as       which people to fetch it as: keys of people() (default: everyone)
    headers  extra request headers, such as {"HX-Request": "true"}

A scenario is a dict:
    name     a short name
    as       the kind of person who acts, a key of people() (default: a roster person)
    steps    (method, path, form, headers) tuples, in order; form and headers
             are optional
"""
from __future__ import annotations

import sqlite3

# ---------------------------------------------------------------- people


def _q(db: str, sql: str, *args):
    con = sqlite3.connect(db)
    try:
        return con.execute(sql, args).fetchall()
    finally:
        con.close()


def people(db: str) -> dict[str, list[tuple[str | None, str]]]:
    """Who to act as, by kind: (user id or None, a label for reports)."""
    roster = _q(db, "SELECT id, display_name FROM user WHERE one_off = 0 AND display_name IS NOT NULL "
                    "ORDER BY display_name LIMIT 3")
    buyers = _q(db, "SELECT u.id, u.display_name FROM user u JOIN grouporder g ON g.owner_id = u.id "
                    "WHERE g.status IN ('open','ordered','on_the_way') GROUP BY u.id ORDER BY g.id")
    advance = _q(db, "SELECT u.id, u.display_name FROM user u JOIN grouporder g ON g.owner_id = u.id "
                     "WHERE g.kind = 'advance' AND g.status = 'open' GROUP BY u.id")
    joined = _q(db, "SELECT u.id, u.display_name FROM user u JOIN orderitem i ON i.target_user_id = u.id "
                    "WHERE i.joined_by IS NOT NULL AND u.one_off = 0 GROUP BY u.id")
    creators = _q(db, "SELECT c.id, c.display_name FROM user c JOIN user m ON m.created_by = c.id "
                      "WHERE c.one_off = 0 GROUP BY c.id")
    lab = lambda rows: [(r[0], r[1]) for r in rows]  # noqa: E731
    out = {
        "new": [(None, "a new visitor")],
        "roster": lab(roster),
        "buyer": lab(buyers),
        "advance": lab(advance),
        "joined": lab(joined),
        "creator": lab(creators),
    }
    out["everyone"] = out["new"] + out["roster"][:2] + out["buyer"][:2] + out["advance"][:1]
    return out


def person(db: str, kind: str) -> str | None:
    rows = people(db).get(kind) or [(None, "")]
    return rows[0][0]


def ids(db: str, uid: str | None) -> dict[str, str]:
    """Values a path may use, for the person uid."""
    def first(sql, *a):
        r = _q(db, sql, *a)
        return str(r[0][0]) if r and r[0][0] is not None else "0"

    return {
        "uid": uid or "nobody",
        # The person's own advance order, or any live advance order.
        "order_id": first("SELECT id FROM grouporder WHERE kind = 'advance' AND status = 'open' "
                          "ORDER BY owner_id = ? DESC, id LIMIT 1", uid or ""),
        # A live join code, and a closed order's code.
        "code": first("SELECT code FROM grouporder WHERE code IS NOT NULL AND status IN "
                      "('open','ordered','on_the_way') ORDER BY id LIMIT 1"),
        "closed_code": first("SELECT code FROM grouporder WHERE code IS NOT NULL AND status IN "
                             "('ready','cancelled','expired') ORDER BY id LIMIT 1"),
        # Someone this person created, and some other roster person.
        "made": first("SELECT id FROM user WHERE created_by = ? ORDER BY created_at LIMIT 1", uid or ""),
        "other": first("SELECT id FROM user WHERE one_off = 0 AND display_name IS NOT NULL AND id != ? "
                       "ORDER BY display_name LIMIT 1", uid or ""),
    }


# ---------------------------------------------------------------- Stage 0

PAGES: list[dict] = []
SCENARIOS: list[dict] = []

# ---------------------------------------------------------------- Stage 1: home and people

PAGES += [
    {"name": "home", "path": "/"},
]

# ---------------------------------------------------------------- Stage 2: orders

# ---------------------------------------------------------------- Stage 3: sharing and joining

# ---------------------------------------------------------------- Stage 4: statistics
