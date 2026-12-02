"""Dump every table of a caffeine database as the Python app's models read it,
as canonical JSON: rows in primary-key order, times as naive UTC with six
digits of microseconds, booleans as true or false.

    <python-repo>/.venv/bin/python -I tools/parity/dump_tables.py <python-repo> <db> > out.json

internal/store's TestReadsMatchPython reads the same database through the Go
store and requires the same JSON.
"""

import json
import os
import sys
from datetime import datetime, timezone

PY_REPO, DB = sys.argv[1], os.path.abspath(sys.argv[2])
sys.path.insert(0, PY_REPO)
os.environ.update(DATABASE_URL=f"sqlite:///{DB}", DEBUG="false", SECRET_KEY="x" * 40)

from sqlmodel import Session, select  # noqa: E402

from app.db import get_engine  # noqa: E402
from app.models import DrinkChange, Order, OrderItem, PlaceName, Round, RoundDrink, SavedDrink, User  # noqa: E402

TABLES = [
    ("user", User, ("id",)),
    ("saveddrink", SavedDrink, ("user_id",)),
    ("grouporder", Order, ("id",)),
    ("orderitem", OrderItem, ("order_id", "target_user_id")),
    ("placename", PlaceName, ("key",)),
    ("round", Round, ("id",)),
    ("rounddrink", RoundDrink, ("id",)),
    ("drinkchange", DrinkChange, ("id",)),
]


def value(v):
    if isinstance(v, datetime):
        if v.tzinfo is not None:
            v = v.astimezone(timezone.utc).replace(tzinfo=None)
        return v.strftime("%Y-%m-%d %H:%M:%S.%f")
    return v


out = {}
with Session(get_engine()) as s:
    for name, model, key in TABLES:
        rows = s.exec(select(model)).all()
        dumped = [{c: value(getattr(r, c)) for c in model.model_fields} for r in rows]
        dumped.sort(key=lambda d: tuple(d[k] for k in key))
        out[name] = dumped
json.dump(out, sys.stdout, ensure_ascii=False, sort_keys=True, indent=1)
