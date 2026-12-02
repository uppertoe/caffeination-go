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
             are optional, and their values may use the same names as the path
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

# More kinds of person and more values for paths, for Stages 1 and 2. They
# wrap people() and ids() above, so the harness picks them up.
_people_before, _ids_before = people, ids


def _one(db: str, sql: str) -> list[tuple[str | None, str]]:
    return [(r[0], r[1]) for r in _q(db, sql)]


def people(db: str) -> dict[str, list[tuple[str | None, str]]]:  # noqa: F811
    out = _people_before(db)
    # Whoever made Pat Visitor, inside the edit window, and Robin Locum,
    # long past it (make_fixture.py).
    out["maker"] = _one(db, "SELECT c.id, c.display_name FROM user c JOIN user m ON m.created_by = c.id "
                            "WHERE m.display_name = 'Pat Visitor'")
    out["locum_maker"] = _one(db, "SELECT c.id, c.display_name FROM user c JOIN user m ON m.created_by = c.id "
                                  "WHERE m.display_name = 'Robin Locum'")
    # The buyer of the everyday order with a one-off guest, of the one they
    # took themselves out of, and of the shared one with joins.
    out["plain_buyer"] = _one(db, "SELECT u.id, u.display_name FROM user u JOIN grouporder g ON g.owner_id = u.id "
                                  "JOIN orderitem i ON i.order_id = g.id JOIN user x ON x.id = i.target_user_id "
                                  "WHERE g.kind = 'everyday' AND g.status = 'open' AND x.one_off = 1 "
                                  "AND g.code IS NULL GROUP BY u.id")
    out["excluder"] = _one(db, "SELECT u.id, u.display_name FROM user u JOIN grouporder g ON g.owner_id = u.id "
                               "WHERE g.status = 'open' AND g.owner_excluded_at IS NOT NULL")
    out["sharer"] = _one(db, "SELECT u.id, u.display_name FROM user u JOIN grouporder g ON g.owner_id = u.id "
                             "WHERE g.kind = 'everyday' AND g.code IS NOT NULL AND g.status IN "
                             "('open','ordered','on_the_way')")
    # Someone with no order at all.
    out["idle"] = _one(db, "SELECT u.id, u.display_name FROM user u WHERE u.one_off = 0 AND u.display_name IS NOT NULL "
                           "AND u.id NOT IN (SELECT owner_id FROM grouporder) "
                           "AND u.id IN (SELECT user_id FROM saveddrink) ORDER BY u.display_name LIMIT 1")
    return out


def _closing(days: float) -> str:
    """A datetime-local value this far from now, in Melbourne."""
    from datetime import datetime, timedelta
    from zoneinfo import ZoneInfo

    t = datetime.now(ZoneInfo("Australia/Melbourne")) + timedelta(days=days)
    return t.strftime("%Y-%m-%dT%H:%M")


def ids(db: str, uid: str | None) -> dict[str, str]:  # noqa: F811
    out = _ids_before(db, uid)
    other = _q(db, "SELECT display_name FROM user WHERE id = ?", out["other"])
    out["other_name"] = other[0][0] if other else ""
    # The id the next order made will have.
    out["next_order"] = str((_q(db, "SELECT max(id) FROM grouporder")[0][0] or 0) + 1)
    # A one-off guest this person created.
    guest = _q(db, "SELECT id FROM user WHERE created_by = ? AND one_off = 1 LIMIT 1", uid or "")
    out["guest"] = guest[0][0] if guest else "nobody"
    # Someone in this person's everyday order, added from the roster.
    line = _q(db, "SELECT i.target_user_id FROM orderitem i JOIN grouporder g ON g.id = i.order_id "
                  "JOIN user u ON u.id = i.target_user_id WHERE g.owner_id = ? AND g.kind = 'everyday' "
                  "AND g.status IN ('open','ordered','on_the_way') AND u.one_off = 0 AND i.joined_by IS NULL "
                  "ORDER BY i.added_at LIMIT 1", uid or "")
    out["in_order"] = line[0][0] if line else "nobody"
    # Someone inactive, for the collapsed group.
    old = _q(db, "SELECT u.id FROM user u JOIN saveddrink s ON s.user_id = u.id WHERE u.one_off = 0 "
                 "AND u.id != ? AND u.last_active_at < datetime('now', '-90 days') ORDER BY u.display_name LIMIT 1",
             uid or "")
    out["inactive"] = old[0][0] if old else "nobody"
    out["soon"] = _closing(2)
    out["past"] = _closing(-1)
    out["too_far"] = _closing(9)
    return out


HX = {"HX-Request": "true"}
NAMED = ["roster", "buyer", "maker"]

PAGES += [
    {"name": "home", "path": "/"},
    {"name": "home-more", "path": "/", "as": ["sharer", "excluder", "plain_buyer", "maker", "locum_maker",
                                             "idle", "joined"]},
    {"name": "me-header", "path": "/me/header", "as": NAMED},
    {"name": "me-name-edit", "path": "/me/name/edit", "as": NAMED},
    {"name": "me-delete", "path": "/me/delete", "as": ["roster", "buyer", "joined", "new"]},
    {"name": "me-drink", "path": "/me/drink", "as": NAMED + ["new"]},
    {"name": "me-drink-edit", "path": "/me/drink/edit", "as": NAMED + ["new"]},
    {"name": "person-edit", "path": "/people/{made}/edit", "as": ["maker", "locum_maker"]},
    {"name": "person-edit-advance", "path": "/people/{made}/edit?order={order_id}", "as": ["maker"]},
    {"name": "person-edit-guest", "path": "/people/{guest}/edit", "as": ["plain_buyer"]},
    {"name": "person-edit-other", "path": "/people/{other}/edit", "as": ["roster"]},
]

SCENARIOS += [
    {"name": "name-yourself", "as": "new", "steps": [
        ("GET", "/"),
        ("POST", "/me/name", {"display_name": "  Zed Newcomer  "}, HX),
        ("GET", "/"),
    ]},
    {"name": "name-taken", "as": "new", "steps": [
        ("POST", "/me/name", {"display_name": "{other_name}"}, HX),
        ("POST", "/me/name", {"display_name": "x" * 41}, HX),
        ("POST", "/me/name", {"display_name": "   "}, HX),
    ]},
    {"name": "claim", "as": "new", "steps": [
        ("POST", "/onboard/claim/{other}", {}, HX),
        ("GET", "/"),
        ("POST", "/onboard/claim/no-such-person", {}, HX),
    ]},
    {"name": "rename", "steps": [
        ("GET", "/me/name/edit", None, HX),
        ("POST", "/me/rename", {"display_name": "Renamed Person"}, HX),
        ("GET", "/me/header", None, HX),
        ("POST", "/me/rename", {"display_name": "{other_name}"}, HX),
        ("POST", "/me/rename", {"display_name": ""}, HX),
        ("POST", "/me/rename", {"display_name": "  "}, HX),
        ("POST", "/me/rename", {}, HX),
    ]},
    {"name": "logout", "steps": [
        ("POST", "/logout", {}, HX),
    ]},
    {"name": "delete-yourself", "steps": [
        ("GET", "/me/delete", None, HX),
        ("POST", "/me/delete", {}, HX),
    ]},
    {"name": "delete-buyer", "as": "plain_buyer", "steps": [
        ("POST", "/me/delete", {}, HX),
    ]},
    {"name": "delete-sharer", "as": "sharer", "steps": [
        ("POST", "/me/delete", {}, HX),
    ]},
    {"name": "delete-joined", "as": "joined", "steps": [
        ("GET", "/me/delete", None, HX),
        ("POST", "/me/delete", {}, HX),
    ]},
    {"name": "save-drink", "steps": [
        ("POST", "/me/drink", {"base_id": "flat_white", "size": "large", "milk": "oat", "sweetener": "one_sugar",
                               "own_cup": "1", "notes": "Extra Hot"}, HX),
        ("POST", "/me/drink", {"base_id": "flat_white", "size": "large", "milk": "oat", "sweetener": "one_sugar",
                               "own_cup": "1", "notes": "Extra Hot"}, HX),
        ("POST", "/me/drink", {"base_id": "espresso", "shots": "2"}, HX),
        ("GET", "/"),
    ]},
    {"name": "save-drink-refused", "steps": [
        ("POST", "/me/drink", {"base_id": "other", "drink_name": "  "}, HX),
        ("POST", "/me/drink", {"base_id": "no_such_drink"}, HX),
        ("POST", "/me/drink", {"base_id": "other", "drink_name": "Coke   Zero"}, HX),
    ]},
    {"name": "first-drink", "as": "new", "steps": [
        ("POST", "/me/name", {"display_name": "Drinkless Newcomer"}, HX),
        ("POST", "/me/drink", {"base_id": "latte"}, HX),
        ("GET", "/"),
    ]},
    {"name": "create-person", "steps": [
        ("POST", "/people", {"display_name": "Quentin Newhire", "base_id": "latte", "milk": "soy"}, HX),
        ("GET", "/order", None, HX),
        ("GET", "/"),
    ]},
    {"name": "create-one-off", "steps": [
        ("POST", "/people", {"display_name": "{other_name}", "one_off": "1", "base_id": "mocha"}, HX),
        ("GET", "/"),
        ("POST", "/order/clear", {}, HX),
    ]},
    {"name": "create-person-refused", "steps": [
        ("POST", "/people", {"display_name": "{other_name}", "base_id": "latte"}, HX),
        ("POST", "/people", {"display_name": " ", "base_id": "latte"}, HX),
        ("POST", "/people", {"display_name": "y" * 41, "base_id": "latte"}, HX),
        ("POST", "/people", {"display_name": "Nameless Drink", "base_id": "other"}, HX),
        ("POST", "/people", {"display_name": "Bad Drink", "base_id": "nope"}, HX),
    ]},
    {"name": "create-person-advance", "as": "advance", "steps": [
        ("POST", "/people", {"display_name": "Planned Guest", "one_off": "1", "base_id": "latte",
                             "order_id": "{order_id}"}, HX),
        ("GET", "/orders/{order_id}"),
        ("POST", "/people", {"display_name": "Too Late", "base_id": "latte", "order_id": "999999"}, HX),
    ]},
    {"name": "edit-person", "as": "maker", "steps": [
        ("GET", "/people/{made}/edit", None, HX),
        ("POST", "/people/{made}/drink", {"base_id": "cappuccino", "size": "regular"}, HX),
        ("POST", "/people/{made}/drink", {"base_id": "other"}, HX),
        ("POST", "/people/{made}/drink?order={order_id}", {"base_id": "piccolo"}, HX),
    ]},
    {"name": "edit-person-late", "as": "locum_maker", "steps": [
        ("GET", "/people/{made}/edit", None, HX),
        ("POST", "/people/{made}/drink", {"base_id": "cappuccino"}, HX),
    ]},
    {"name": "edit-guest", "as": "plain_buyer", "steps": [
        ("POST", "/people/{guest}/drink", {"base_id": "chai_latte", "temp": "iced"}, HX),
        ("POST", "/order/remove/{guest}?from=list", {}, HX),
    ]},
]

# ---------------------------------------------------------------- Stage 2: orders

PAGES += [
    {"name": "order", "path": "/order", "as": ["roster", "buyer", "sharer", "plain_buyer", "excluder", "new"]},
    {"name": "order-hx", "path": "/order", "as": ["buyer", "sharer"], "headers": HX},
    {"name": "advance-page", "path": "/orders/{order_id}", "as": ["advance", "roster"]},
    {"name": "advance-page-hx", "path": "/orders/{order_id}", "as": ["advance", "roster"], "headers": HX},
    {"name": "advance-delete", "path": "/orders/{order_id}/delete", "as": ["advance", "roster"], "headers": HX},
    {"name": "advance-bad-id", "path": "/orders/abc/delete", "as": ["advance"]},
    {"name": "plan-form", "path": "/orders/new", "as": ["roster"], "headers": HX},
    {"name": "share-form", "path": "/order/share", "as": ["roster"], "headers": HX},
    {"name": "share-panel", "path": "/order/share/panel", "as": ["sharer", "buyer", "roster", "advance"],
     "headers": HX},
    {"name": "share-panel-advance", "path": "/orders/{order_id}/share/panel", "as": ["advance"], "headers": HX},
    {"name": "live", "path": "/order/live", "as": ["sharer", "buyer"], "headers": HX},
    {"name": "live-advance", "path": "/orders/{order_id}/live", "as": ["advance", "roster"], "headers": HX},
]

SCENARIOS += [
    {"name": "add-remove", "as": "plain_buyer", "steps": [
        ("POST", "/order/add/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("POST", "/order/remove/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("POST", "/order/add/{other}", {}, HX),
        ("POST", "/order/remove/{in_order}?from=list", {}, HX),
        ("POST", "/order/add/{inactive}", {}, {**HX, "HX-Target": "roster-{inactive}"}),
        ("POST", "/order/add/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("POST", "/order/add/no-such-person", {}, HX),
    ]},
    {"name": "first-add", "as": "idle", "steps": [
        ("GET", "/"),
        ("POST", "/order/add/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("POST", "/order/remove/{other}?from=list", {}, HX),
    ]},
    {"name": "take-yourself-out", "as": "plain_buyer", "steps": [
        ("POST", "/order/remove/{uid}", {}, HX),
        ("GET", "/"),
        ("POST", "/order/add/{uid}", {}, HX),
    ]},
    {"name": "take-yourself-out-empty", "as": "idle", "steps": [
        ("POST", "/order/remove/{uid}", {}, HX),
        ("GET", "/order", None, HX),
    ]},
    {"name": "clear", "as": "plain_buyer", "steps": [
        ("POST", "/order/clear", {}, HX),
        ("GET", "/"),
    ]},
    {"name": "clear-shared", "as": "sharer", "steps": [
        ("POST", "/order/clear", {}, HX),
    ]},
    {"name": "advance-new", "steps": [
        ("GET", "/orders/new", None, HX),
        ("POST", "/orders", {"when": "chosen", "name": "", "closes_at": "{soon}"}, HX),
        ("POST", "/orders", {"when": "chosen", "name": "Journal club", "closes_at": "{past}"}, HX),
        ("POST", "/orders", {"when": "chosen", "name": "Journal club", "closes_at": "{too_far}"}, HX),
        ("POST", "/orders", {"when": "chosen", "name": "Journal club", "closes_at": "not a time"}, HX),
        ("POST", "/orders", {"when": "chosen", "name": "  The   journal club ", "closes_at": "{soon}",
                             "location": "Seminar room", "max_drinks": "12"}, HX),
        ("GET", "/orders/{next_order}"),
        ("POST", "/orders/{next_order}/add/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("GET", "/"),
        ("GET", "/orders/{next_order}/delete", None, HX),
        ("POST", "/orders/{next_order}/clear", {}, HX),
        ("GET", "/orders/{next_order}"),
    ]},
    {"name": "advance-controls", "as": "advance", "steps": [
        ("POST", "/orders/{order_id}/cap", {"max_drinks": "3"}, HX),
        ("POST", "/orders/{order_id}/closing", {"closes_at": "{too_far}"}, HX),
        ("POST", "/orders/{order_id}/closing", {"closes_at": "{soon}"}, HX),
        ("POST", "/orders/{order_id}/remove/{uid}", {}, HX),
        ("POST", "/orders/{order_id}/joins/close", {}, HX),
        ("GET", "/"),
        ("POST", "/orders/{order_id}/joins/extend", {}, HX),
        ("POST", "/orders/{order_id}/closing", {"closes_at": "{past}"}, HX),
        ("POST", "/orders/{order_id}/status", {"status": "ordered", "message": "On my way to the café"}, HX),
        ("GET", "/orders/{order_id}"),
        ("POST", "/orders/{order_id}/status", {"status": "ready"}, HX),
        ("GET", "/orders/{order_id}"),
    ]},
    {"name": "share", "as": "plain_buyer", "steps": [
        ("GET", "/order/share", None, HX),
        ("POST", "/order/share", {"when": "chosen", "closes_at": "{past}", "name": "x"}, HX),
        ("POST", "/order/share", {"when": "soon", "name": " Friday   meeting ", "location": "",
                                  "max_drinks": "1_0"}, HX),
        ("GET", "/"),
        ("POST", "/order/cap", {"max_drinks": "99"}, HX),
        ("POST", "/order/cap", {"max_drinks": "nonsense"}, HX),
        ("POST", "/order/joins/extend", {}, HX),
        ("POST", "/order/code/replace", {}, HX),
        ("POST", "/order/add/{other}", {}, {**HX, "HX-Target": "roster-{other}"}),
        ("POST", "/order/joins/close", {}, HX),
        ("POST", "/order/joins/extend", {}, HX),
        ("POST", "/order/share/stop", {}, HX),
        ("GET", "/"),
    ]},
    {"name": "sharer-controls", "as": "sharer", "steps": [
        ("GET", "/"),
        ("POST", "/order/remove/{in_order}?from=list", {}, HX),
        ("POST", "/order/status", {"status": "open"}, {**HX, "HX-Target": "share-panel"}),
        ("POST", "/order/status", {"status": "on_the_way", "message": "  Nearly   there  "}, HX),
        ("POST", "/order/status", {"status": "ordered"}, HX),
        ("POST", "/order/status", {"status": "ready", "message": "On the bench"}, {**HX, "HX-Target": "share-panel"}),
        ("GET", "/"),
    ]},
    {"name": "stop-sharing", "as": "plain_buyer", "steps": [
        ("POST", "/order/share", {"when": "soon"}, HX),
        ("POST", "/order/share/stop", {}, HX),
        ("POST", "/order/share/stop", {}, HX),
    ]},
    {"name": "ready-unshared", "as": "plain_buyer", "steps": [
        ("POST", "/order/status", {"status": "ready"}, HX),
        ("POST", "/order/joins/close", {}, HX),
    ]},
]

# ---------------------------------------------------------------- Stage 3: sharing and joining

# The joiner's pages. The fixture has a live everyday order that the buyer
# has ordered ({code}: closed to new drinks, with a guest and two roster
# people who joined), an open advance order ({advance_code}: taking drinks),
# and a ready and a cancelled order closed within the hour. Scenarios act on
# the advance order, whose code is in the fixture, since a code an app makes
# differs between the two. A guest's line has an id each app draws at
# random, so removing a guest's line is left to the Go tests; a roster
# person's line is changed and removed here.
#
# Unknown codes count against the address for a minute, in each app alike,
# so the page checks try few of them, and last.

_people_before_join, _ids_before_join = people, ids


def people(db: str) -> dict[str, list[tuple[str | None, str]]]:  # noqa: F811
    out = _people_before_join(db)
    # Someone on the roster with no usual drink and no order of their own.
    out["drinkless"] = _one(db, "SELECT u.id, u.display_name FROM user u WHERE u.one_off = 0 "
                                "AND u.display_name IS NOT NULL AND u.id NOT IN (SELECT user_id FROM saveddrink) "
                                "AND u.id NOT IN (SELECT owner_id FROM grouporder) ORDER BY u.display_name LIMIT 1")
    return out


def _order_key(db: str, order_id: str) -> str:
    from datetime import datetime, timezone

    created = _q(db, "SELECT created_at FROM grouporder WHERE id = ?", order_id)[0][0]
    t = datetime.fromisoformat(created).replace(tzinfo=timezone.utc)
    return f"{order_id}.{int(t.timestamp())}"


def _legacy_join(db: str) -> str:
    """A join cookie as the Python app signs it, for a device that joined the
    ordered order as its guest and the cancelled order: someone part way
    through an order at the move to Go."""
    import sys

    from itsdangerous import URLSafeSerializer

    secret = getattr(sys.modules.get("__main__"), "SECRET", "")
    guest = _q(db, "SELECT i.order_id, i.target_user_id, i.joined_by FROM orderitem i JOIN user u "
                   "ON u.id = i.target_user_id WHERE u.one_off = 1 AND i.joined_by LIKE 'g_%' LIMIT 1")
    cancelled = _q(db, "SELECT id FROM grouporder WHERE status = 'cancelled' LIMIT 1")
    orders, selves = {}, {}
    if guest:
        key = _order_key(db, str(guest[0][0]))
        orders[key], selves[key] = guest[0][2], guest[0][1]
    if cancelled:
        orders[_order_key(db, str(cancelled[0][0]))] = "g_cancelledjoiner"
    return URLSafeSerializer(secret, salt="join").dumps({"o": orders, "l": "Theatre 3", "s": selves})


def ids(db: str, uid: str | None) -> dict[str, str]:  # noqa: F811
    out = _ids_before_join(db, uid)

    def first(sql):
        r = _q(db, sql)
        return str(r[0][0]) if r and r[0][0] is not None else "0"

    out["advance_code"] = first("SELECT code FROM grouporder WHERE kind = 'advance' AND status = 'open' "
                                "AND code IS NOT NULL ORDER BY id LIMIT 1")
    out["cancelled_code"] = first("SELECT code FROM grouporder WHERE status = 'cancelled' AND code IS NOT NULL "
                                  "ORDER BY id LIMIT 1")
    out["legacy_join"] = _legacy_join(db)
    out["long_name"] = "Bartholomew " * 5
    out["long_place"] = "The far end of the corridor past the lifts on level " * 2
    return out


_JOIN_PEOPLE = ["new", "roster", "joined"]

PAGES += [
    {"name": "join-entry", "path": "/join", "as": _JOIN_PEOPLE},
    {"name": "join-entry-hx", "path": "/join", "as": ["new"], "headers": HX},
    {"name": "join-entry-dialog", "path": "/join?dialog=1", "as": ["roster"], "headers": HX},
    {"name": "join-entry-dialog-plain", "path": "/join?dialog=1", "as": ["roster"]},
    {"name": "join-entry-code", "path": "/join?code={code}", "as": ["new"]},
    {"name": "join-entry-code-dialog", "path": "/join?dialog=1&code={code}", "as": ["roster"], "headers": HX},
    {"name": "j-ordered", "path": "/j/{code}", "as": _JOIN_PEOPLE + ["sharer"]},
    {"name": "j-ordered-hx", "path": "/j/{code}", "as": _JOIN_PEOPLE, "headers": HX},
    {"name": "j-ordered-poll", "path": "/j/{code}?v=000000000000", "as": ["joined"], "headers": HX},
    {"name": "j-advance", "path": "/j/{advance_code}", "as": _JOIN_PEOPLE + ["idle", "drinkless", "advance"]},
    {"name": "j-advance-hx", "path": "/j/{advance_code}", "as": ["new", "idle"], "headers": HX},
    {"name": "j-advance-mode", "path": "/j/{advance_code}?mode=oneoff", "as": ["new", "idle"], "headers": HX},
    {"name": "j-advance-mode", "path": "/j/{advance_code}?mode=usual", "as": ["drinkless"], "headers": HX},
    {"name": "j-advance-mode", "path": "/j/{advance_code}?mode=guest", "as": ["idle"], "headers": HX},
    {"name": "j-advance-mode", "path": "/j/{advance_code}?mode=nonsense", "as": ["idle"], "headers": HX},
    {"name": "j-advance-poll", "path": "/j/{advance_code}?v=000000000000", "as": ["new"], "headers": HX},
    {"name": "join-save", "path": "/join/save/{advance_code}", "as": ["new", "roster"]},
    # Unknown codes, last: each counts against the address.
    {"name": "j-finished", "path": "/j/{closed_code}", "as": ["new"]},
    {"name": "j-bad", "path": "/j/x", "as": ["new"]},
    {"name": "j-bad", "path": "/j/bktwqv", "as": ["new"], "headers": HX},
    {"name": "join-entry-bad", "path": "/join?code=b%20k", "as": ["new"]},
    {"name": "join-entry-bad-dialog", "path": "/join?dialog=1&code=bktwqv", "as": ["roster"], "headers": HX},
]

_J = "/j/{advance_code}"

SCENARIOS += [
    # A guest: refusals of the form, joining, the same form again, a drink
    # for a colleague, the device's limit, and changing their own drink.
    {"name": "join-guest", "as": "new", "steps": [
        ("GET", _J),
        ("POST", _J + "/guest", {"display_name": "   ", "base_id": "latte"}, HX),
        ("POST", _J + "/guest", {"display_name": "Gus", "base_id": "no_such_drink"}, HX),
        ("POST", _J + "/guest", {"display_name": "Gus", "base_id": "other", "drink_name": " "}, HX),
        ("POST", _J + "/guest", {"display_name": "  Gus   Guest ", "base_id": "flat_white", "milk": "oat",
                                 "location": "  Day   surgery "}, HX),
        ("GET", _J),
        ("POST", _J + "/guest", {"display_name": "Gus Guest", "base_id": "flat_white", "milk": "oat"}, HX),
        ("GET", _J + "?mode=colleague", None, HX),
        ("POST", _J + "/guest", {"display_name": "", "base_id": "latte", "mode": "colleague"}, HX),
        ("POST", _J + "/guest", {"display_name": "{long_name}", "base_id": "piccolo", "mode": "colleague",
                                 "location": "{long_place}"}, HX),
        ("POST", _J + "/guest", {"display_name": "Third", "base_id": "latte", "mode": "colleague"}, HX),
        ("GET", _J + "?mode=change", None, HX),
        ("POST", _J + "/one-off", {"mode": "change", "base_id": "other", "drink_name": ""}, HX),
        ("POST", _J + "/one-off", {"mode": "change", "base_id": "long_black"}, HX),
        ("POST", _J + "/one-off", {"mode": "oneoff", "base_id": "latte"}, HX),
        ("POST", _J + "/usual", {}, HX),
        ("GET", _J),
    ]},
    # Someone on the roster: their usual in one tap, then every change to
    # their line, a colleague's drink, and removing their own.
    {"name": "join-usual", "as": "idle", "steps": [
        ("GET", _J),
        ("POST", _J + "/usual", {"location": "  Theatre   9 "}, HX),
        ("GET", _J),
        ("POST", _J + "/usual", {}, HX),
        ("GET", _J + "?mode=location&line={uid}", None, HX),
        ("POST", _J + "/line/{uid}/location", {"location": "PACU"}, HX),
        ("POST", _J + "/line/{uid}/location", {"location": ""}, HX),
        ("GET", _J + "?mode=change", None, HX),
        ("POST", _J + "/one-off", {"mode": "change", "base_id": "no_such_drink"}, HX),
        ("POST", _J + "/one-off", {"mode": "change", "base_id": "long_black"}, HX),
        ("POST", _J + "/line/{uid}/usual", {}, HX),
        ("POST", _J + "/guest", {"display_name": "Cara Colleague", "base_id": "mocha", "mode": "colleague"}, HX),
        ("POST", _J + "/guest", {"display_name": "Dan", "base_id": "mocha", "mode": "colleague"}, HX),
        ("POST", _J + "/line/{uid}/remove", {}, HX),
        ("POST", _J + "/line/{other}/remove", {}, HX),
        ("GET", _J),
    ]},
    # A one-off, a refused one, and one saved as the usual.
    {"name": "join-one-off", "as": "idle", "steps": [
        ("GET", _J + "?mode=oneoff"),
        ("POST", _J + "/one-off", {"mode": "oneoff", "base_id": "other", "drink_name": ""}, HX),
        ("POST", _J + "/one-off", {"mode": "oneoff", "base_id": "piccolo", "location": "Tearoom"}, HX),
        ("GET", "/"),
    ]},
    {"name": "join-new-usual", "as": "drinkless", "steps": [
        ("GET", _J),
        ("POST", _J + "/usual", {}, HX),
        ("POST", _J + "/one-off", {"mode": "new_usual", "base_id": "cappuccino", "size": "large",
                                   "save_usual": "1"}, HX),
        ("GET", "/"),
    ]},
    # Refusals: the buyer fills the order and locks it, and a colleague on
    # the same device (claiming another name) is turned away.
    {"name": "join-refused", "as": "advance", "steps": [
        ("GET", _J),
        ("POST", "/orders/{order_id}/cap", {"max_drinks": "1"}, HX),
        ("POST", "/onboard/claim/{other}", {}, HX),
        ("GET", _J),
        ("POST", _J + "/usual", {}, HX),
        ("POST", _J + "/guest", {"display_name": "Late", "base_id": "latte", "mode": "colleague"}, HX),
        ("POST", "/onboard/claim/{uid}", {}, HX),
        ("POST", "/orders/{order_id}/cap", {"max_drinks": "20"}, HX),
        ("POST", "/orders/{order_id}/joins/close", {}, HX),
        ("POST", "/onboard/claim/{other}", {}, HX),
        ("GET", _J),
        ("POST", _J + "/usual", {}, HX),
        ("POST", _J + "/one-off", {"base_id": "latte"}, HX),
        ("GET", "/j/{closed_code}"),
    ]},
    # Unknown codes count against the address; a device that joined the
    # order is never refused.
    {"name": "join-attempts", "as": "new", "steps": [
        *[("GET", "/j/BBBBBB") for _ in range(10)],
        ("GET", _J),
        ("GET", "/join?code={advance_code}"),
        ("GET", "/join?code={code}", None, {"Cookie": "join={legacy_join}"}),
        ("GET", "/j/{code}", None, {"Cookie": "join={legacy_join}"}),
    ]},
    # The Python app's join cookie, from someone part way through an order
    # at the move: the guest's line in the ordered order, and the cancelled
    # order.
    {"name": "join-legacy-cookie", "as": "new", "steps": [
        ("GET", "/j/{code}", None, {"Cookie": "join={legacy_join}"}),
        ("GET", "/j/{code}", None, {**HX, "Cookie": "join={legacy_join}"}),
        ("GET", "/j/{cancelled_code}", None, {"Cookie": "join={legacy_join}"}),
        ("GET", "/j/{closed_code}", None, {"Cookie": "join={legacy_join}"}),
        ("GET", "/join/save/{code}", None, {"Cookie": "join={legacy_join}"}),
        ("GET", "/"),
    ]},
    # A guest keeping their drink as their usual, under a name on the roster.
    {"name": "join-save-taken", "as": "new", "steps": [
        ("POST", _J + "/guest", {"display_name": "{other_name}", "base_id": "long_black"}, HX),
        ("GET", "/join/save/{advance_code}"),
        ("POST", "/join/save/{advance_code}/new", {"display_name": " "}),
        ("POST", "/join/save/{advance_code}/new", {"display_name": "{other_name}"}),
        ("POST", "/join/save/{advance_code}/claim", {}),
        ("GET", "/"),
        ("GET", _J),
    ]},
    {"name": "join-save-new", "as": "new", "steps": [
        ("POST", _J + "/guest", {"display_name": "{other_name}", "base_id": "long_black"}, HX),
        ("POST", "/join/save/{advance_code}/new", {"display_name": "  Brand   New Person  "}),
        ("GET", "/"),
        ("GET", "/join/save/{advance_code}"),
    ]},
    {"name": "join-save-free", "as": "new", "steps": [
        ("POST", _J + "/guest", {"display_name": "Wholly Unknown", "base_id": "chai_latte"}, HX),
        ("GET", "/join/save/{advance_code}"),
        ("GET", "/"),
    ]},
    {"name": "join-dialog", "as": "roster", "steps": [
        ("GET", "/join?dialog=1&code={advance_code}", None, HX),
        ("GET", "/join?dialog=1&code=bktwqv", None, HX),
        ("GET", "/join?code={advance_code}"),
    ]},
]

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
