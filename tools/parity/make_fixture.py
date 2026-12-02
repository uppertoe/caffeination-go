"""Build the parity fixture: a caffeine database made by the Python app's own
code, with every kind of row the app keeps.

    <python-repo>/.venv/bin/python -I tools/parity/make_fixture.py <python-repo> <out.db>

The data is seeded, so the same command makes the same people, drinks and
orders every time; only the ids the Python code draws at random differ.
"""

import os
import random
import sys
from datetime import datetime, timedelta, timezone

PY_REPO, OUT = sys.argv[1], os.path.abspath(sys.argv[2])
sys.path.insert(0, PY_REPO)
if os.path.exists(OUT):
    os.remove(OUT)
os.environ.update(DATABASE_URL=f"sqlite:///{OUT}", DEBUG="true", WARM_ON_STARTUP="false")

from sqlmodel import Session  # noqa: E402

from app import joining, orders, sharing  # noqa: E402
from app.db import get_engine, init_db  # noqa: E402
from app.drinks import normalize, upsert_saved_drink  # noqa: E402
from app.menu import DRINKS, MILK_LABELS, SIZE_LABELS, STRENGTH_LABELS, SWEETENER_LABELS, TEMP_LABELS  # noqa: E402
from app.models import DrinkChange, Order, PlaceName, Round, RoundDrink, User  # noqa: E402
from app.users import create_named_user  # noqa: E402

rng = random.Random(20261202)
NOW = datetime.now(timezone.utc)

FIRST = ["Ana", "Ben", "Chloé", "Dev", "Eamonn", "Fatima", "Grace", "Hamish", "Ines", "Jun", "Kirra", "Liam",
         "Mei", "Niamh", "Oskar", "Priya", "Quinn", "Rosa", "Sione", "Tariq", "Uma", "Vikram", "Wen", "Xavier",
         "Yasmin", "Zoë", "Ali", "Bea", "Cormac", "Dana", "Élodie", "Finn", "Gus", "Hana", "Ivo", "Jess"]
LAST = ["Nguyen", "O'Brien", "Smith", "Kaur", "Rossi", "Tanaka", "Walsh", "Okafor", "Müller", "Silva"]
PLACES = ["Theatre 3", "Level 3 tearoom", "PACU", "Day surgery", "ED resus", "Cardiac theatres"]


def random_form(drink_id: str) -> dict:
    form = {
        "base_id": drink_id,
        "temp": rng.choice(list(TEMP_LABELS)),
        "size": rng.choice(list(SIZE_LABELS)),
        "milk": rng.choice(list(MILK_LABELS)),
        "strength": rng.choice(list(STRENGTH_LABELS)),
        "sweetener": rng.choice(list(SWEETENER_LABELS)),
        "length": rng.choice(["short", "long"]),
        "shots": str(rng.choice([1, 2, 3])),
    }
    if rng.random() < 0.2:
        form["own_cup"] = "on"
    if rng.random() < 0.15:
        form["notes"] = rng.choice(["extra hot please", "half sugar", "in a mug", "no lid"])
    if drink_id == "other":
        form["drink_name"] = rng.choice(["Chai latte", "Hot chocolate", "Matcha", "Turmeric latte"])
    return form


def random_drink() -> dict:
    while True:
        d = normalize(rng.choice(DRINKS).id, {})
        drink = rng.choice(DRINKS)
        d = normalize(drink.id, random_form(drink.id))
        if d is not None:
            return d


def main() -> None:
    init_db()
    with Session(get_engine()) as s:
        people = []
        names = set()
        while len(people) < 40:
            name = f"{rng.choice(FIRST)} {rng.choice(LAST)}"
            if name.lower() in names:
                continue
            names.add(name.lower())
            u = create_named_user(s, name)
            # A spread of activity, so the roster has an inactive part.
            u.created_at = NOW - timedelta(days=rng.randint(10, 400))
            u.last_active_at = NOW - timedelta(days=rng.choice([0, 0, 1, 3, 20, 60, 120, 200]))
            s.add(u)
            s.commit()
            if rng.random() < 0.9:
                upsert_saved_drink(s, u.id, random_drink())
                if rng.random() < 0.4:
                    upsert_saved_drink(s, u.id, random_drink())
            people.append(u)

        # Someone created on another's behalf, still inside the edit window,
        # and one long past it.
        made = create_named_user(s, "Pat Visitor", created_by=people[0].id)
        upsert_saved_drink(s, made.id, random_drink(), changed_by=people[0].id)
        old = create_named_user(s, "Robin Locum", created_by=people[1].id)
        old.created_at = NOW - timedelta(days=5)
        s.add(old)
        s.commit()

        # Everyday orders: one with lines and a one-off guest, one where the
        # buyer has taken themselves out, one with a one-off drink.
        buyer = people[2]
        for p in people[5:11]:
            orders.add_to_order(s, buyer.id, p.id)
        guest = create_named_user(s, "Sam (visitor)", created_by=buyer.id, one_off=True)
        upsert_saved_drink(s, guest.id, random_drink(), changed_by=buyer.id)
        orders.add_to_order(s, buyer.id, guest.id)
        orders.add_to_order(s, buyer.id, made.id)

        excluder = people[3]
        for p in people[11:14]:
            orders.add_to_order(s, excluder.id, p.id)
        orders.remove_from_order(s, excluder.id, excluder.id)

        # A shared everyday order with joins, a guest who joined by code, and
        # an update sent.
        sharer = people[4]
        for p in people[14:16]:
            orders.add_to_order(s, sharer.id, p.id)
        order = orders.live_order(s, sharer.id)
        sharing.share_order(s, order, name="Tuesday education meeting", location="Level 3 tearoom", max_drinks=10)
        s.refresh(order)
        joining.join_as_self(s, order, people[16], location="Theatre 3")
        joining.join_as_self(s, order, people[17], location=None, drink=random_drink())
        joining.join_as_guest(s, order, joining.new_joiner_id(), name="Alex from ICU", drink=random_drink(),
                              location="PACU")
        sharing.send_update(s, order, "ordered", "Ordering now")

        # An advance order for next week, shared, with lines.
        planner = people[18]
        adv = Order(owner_id=planner.id, kind="advance", status="open",
                    created_at=NOW - timedelta(hours=3))
        s.add(adv)
        s.commit()
        s.refresh(adv)
        for p in people[19:22]:
            orders.add_to_order(s, planner.id, p.id, adv.id)
        sharing.share_order(s, adv, closes_at=NOW + timedelta(days=6), name="Grand rounds", location="Lecture theatre")

        # Orders closed within the last day, so joiners can still see how they
        # ended, and recorded as rounds.
        for owner, status in ((people[22], "ready"), (people[23], "cancelled")):
            for p in people[24:27]:
                orders.add_to_order(s, owner.id, p.id)
            o = orders.live_order(s, owner.id)
            sharing.share_order(s, o)
            s.refresh(o)
            if status == "ready":
                sharing.send_update(s, o, "ordered", None)
                sharing.send_update(s, o, "ready", "On the bench")
            else:
                orders.clear_order(s, owner.id)

        # Rounds across six months, for the statistics.
        for _ in range(120):
            placed = NOW - timedelta(days=rng.uniform(0, 180), hours=rng.uniform(0, 8))
            members = rng.sample(people, rng.randint(2, 9))
            r = Round(placed_at=placed, drink_count=len(members), owner_id=members[0].id)
            s.add(r)
            s.commit()
            s.refresh(r)
            for m in members:
                d = random_drink()
                s.add(RoundDrink(round_id=r.id, user_id=None if rng.random() < 0.08 else m.id,
                                 base_id=d["base_id"], temp=d["temp"], size=d.get("size"), milk=d.get("milk"),
                                 strength=d["strength"], sweetener=d["sweetener"], length=d.get("length"),
                                 shots=d.get("shots"), own_cup=d.get("own_cup", False),
                                 has_notes=bool(d.get("notes")), guest=rng.random() < 0.05))
            s.commit()

        # Older drink history for some people.
        for p in rng.sample(people, 15):
            d = random_drink()
            s.add(DrinkChange(user_id=p.id, changed_at=NOW - timedelta(days=rng.randint(30, 300)),
                              base_id=d["base_id"], temp=d["temp"], size=d.get("size"), milk=d.get("milk"),
                              strength=d["strength"], sweetener=d["sweetener"], length=d.get("length"),
                              shots=d.get("shots"), own_cup=d.get("own_cup", False), drink_name=d.get("drink_name")))
        s.commit()

        for place in PLACES:
            s.merge(PlaceName(key=place.casefold(), name=place, uses=rng.randint(1, 30),
                              last_used_at=NOW - timedelta(days=rng.randint(0, 90))))
        s.commit()
    print(OUT)


main()
