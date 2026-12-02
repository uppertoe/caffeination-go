---
title: Caffeine
summary: Caffeine lets colleagues keep a usual coffee order and put together a group order for the café, ready to read out at the till.
status: in development
contact: Eamonn Upperton
decided-by: Eamonn Upperton
weight: 50
---

Each person enters their name and their usual drink once. Whoever is going to
the café adds people from the list, and caffeine gives a summary to read out
at the till, such as "2× small latte, 1× flat white, oat". A buyer can also
share an order by a six-letter code, so that colleagues add their own drinks,
including from a phone outside the hospital network, and can send everyone
who joined an update as the order is placed and comes back.

Caffeine runs separately on the RCH and MCH servers, each with its own list
of people. It was written in Python and moved to Go on vps-app-template in
December 2026 without changing what it does or what it holds.

## Who does what

| Role | Held by | Does in the app |
|---|---|---|
| User | Staff at the hospital's domains, and anyone on the hospital's network without signing in | Keeps a usual drink, builds and shares orders, sees the statistics |
| Anyone with a join code | A colleague the buyer has sent the code | Adds a drink to that one order while it takes drinks |

Caffeine does not use the gateway's sign-in to decide who someone is. A device
remembers the person who chose their name on it, in a signed cookie, so that a
shared computer on the ward and a personal phone both work.

## Connections

The [connections](connections.md) page lists every service that sends
information to the app and every service the app sends information to.
