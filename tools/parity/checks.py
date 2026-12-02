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

# The fixture fills every statistics section. The waiting sections and the
# empty department were checked on copies of it with rows removed: with no
# saved drinks or rounds; with 13 saved drinks and the latest 10 rounds;
# and with 5 saved drinks and the latest 22 rounds.

# Who has been in the most rounds, to see the statistics as someone the
# round log counts.
_people_before_stats = people


def people(db: str) -> dict[str, list[tuple[str | None, str]]]:  # noqa: F811
    out = _people_before_stats(db)
    out["rounder"] = [(r[0], r[1]) for r in _q(
        db, "SELECT u.id, u.display_name FROM user u JOIN rounddrink d ON d.user_id = u.id "
            "WHERE u.one_off = 0 GROUP BY u.id ORDER BY count(*) DESC, u.display_name LIMIT 1")]
    return out


_STATS_PEOPLE = ["new", "roster", "rounder"]
_HX_STATS = {"HX-Request": "true", "HX-Target": "stats"}
_HX = {"HX-Request": "true"}

PAGES += [
    {"name": "stats", "path": "/stats", "as": _STATS_PEOPLE},
    {"name": "stats", "path": "/stats?who=all", "as": _STATS_PEOPLE},
    {"name": "stats", "path": "/stats?who=active", "as": ["roster"], "headers": _HX_STATS},
    {"name": "stats", "path": "/stats?who=all", "as": ["rounder"], "headers": _HX_STATS},
    {"name": "stats-unusual", "path": "/stats/unusual?who=active&base_id=latte&temp=hot&size=small&milk=oat"
                                      "&strength=regular&sweetener=none", "as": _STATS_PEOPLE, "headers": _HX},
    {"name": "stats-unusual", "path": "/stats/unusual?who=all&base_id=matcha_latte&temp=iced&size=large&milk=soy"
                                      "&strength=decaf&sweetener=honey", "as": ["roster"], "headers": _HX},
    {"name": "stats-unusual", "path": "/stats/unusual?who=active&base_id=espresso&shots=2&sweetener=two_sugar",
     "as": ["rounder"], "headers": _HX},
    {"name": "stats-unusual", "path": "/stats/unusual?who=all&base_id=macchiato&length=long&milk=almond",
     "as": ["new"], "headers": _HX},
    {"name": "stats-unusual", "path": "/stats/unusual?who=active&base_id=other&drink_name=Tea", "as": ["roster"],
     "headers": _HX},
    {"name": "stats-unusual", "path": "/stats/unusual?base_id=long_black&size=large&temp=extra_hot",
     "as": ["roster"], "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?who=active&allocation=2&seen=2&hits=0", "as": ["new"],
     "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?who=active&allocation=7&seen=7&hits=3", "as": ["roster"],
     "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?who=all&allocation=1", "as": ["rounder"], "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?who=all&allocation=999&seen=40&hits=99", "as": ["new"],
     "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?allocation=0&seen=0&hits=-4", "as": ["new"], "headers": _HX},
    {"name": "stats-randomise", "path": "/stats/randomise?allocation=abc", "as": ["new"], "headers": _HX},
]
