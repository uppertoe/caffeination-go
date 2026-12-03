# Moving caffeine from Python to Go

The goal is a 1:1 copy of the Python app (`uppertoe/caffeination`, `main` at
39a4929: about 7,300 lines of Python, 2,800 of templates, 2,450 of CSS and
780 of JavaScript) on vps-app-template and vps-app-kit v0.9.0. "1:1" means
the same pages, the same behaviour and the same database, so that the
cut-over on each server is a change of image rather than a migration of data,
and rolling back is a change of image too.

The Python source is the reference throughout. A local checkout is at
`../coffee-rch` (branch `main`); its `tests/` describe the behaviour in detail.

This file is the plan and the record of progress. Each stage ends with a
parity check that passes or fails, and a stage is done only when it passes.

## What stays the same

- **The database.** The Go app opens the existing SQLite file in place.
  Migration `0001_init.sql` creates the eight tables (`user`, `saveddrink`,
  `grouporder`, `orderitem`, `placename`, `round`, `rounddrink`,
  `drinkchange`) and their indexes exactly as the Python app does, with
  `IF NOT EXISTS`, so a production database is left as it is. The kit adds
  `kit_migrations`, which Python never reads.
- **Stored formats.** Times are SQLAlchemy's naive UTC text,
  `2006-01-02 15:04:05.000000`; booleans are 0 and 1; ids are what Python
  makes (`secrets.token_urlsafe(12)`: 16 characters of base64url). The
  template's RFC 3339 convention does not apply to this database, so that
  either app can run on it.
- **Identity.** A visitor is the person their device cookie names, as now.
  The Go app reads the Python cookies (`coffee_id`, salt `identity`; `join`,
  salt `join`) once through `device.AcceptItsDangerous` with the old
  `SECRET_KEY`, and rewrites them as `__Host-coffee` and `__Host-joined`.
  The gateway's identity is not used to decide who someone is.
- **Behaviour and copy.** Every page, fragment, status code, `HX-*` header
  and message is the Python one. Wording changes, if any, come later and
  separately.
- **Per-server settings.** `APP_NAME` (such as `caffeine@RCH`), `TAGLINE`,
  `TIMEZONE`, and, new, `ORGANISATION` and `CONTACT_EMAIL`, which override
  `brand/brand.yaml`.

## Where the template's rules force a change

| Rule | What caffeine does today | What the Go version does |
|---|---|---|
| Every route has an access level | Caddy gives the Caffeine User role, including to the hospital network; `/j/*`, `/static/*`, `/assets/*` and `/site.webmanifest` are open | Gated routes use `access.UserOrNetwork()`; the open paths are `access.Public` with their reasons |
| No cookies outside the kit | `itsdangerous` cookies through Starlette | `device` cookies, reading the old ones once |
| No inline JavaScript | Inline Alpine expressions (about 320 attributes), 10 inline `x-data` objects, 6 `<script>` blocks, one `hx-on` | Named `Alpine.data` components in `static/js/`, Alpine's CSP build; JSON moves into `data-` attributes |
| No inline styles | 43 `style=` attributes | Classes, or values in `data-` attributes applied by a component |
| No `template.HTML` | `qr_svg` returns markup | The QR code is drawn by a template from a matrix of cells |
| Third-party files recorded | Pico 2.0.6, htmx 2.0.3, Alpine 3.14 | Pico vendored and recorded; the template's htmx 2.0.11 and Alpine CSP 3.17.5 |
| `data_class` | Staff names are stored | `personal`, with the privacy page and `design-docs/privacy.md` |

Lessons from the neverdrugs move: give `x-bind:class` an object, never a
string, or a class the server rendered never comes off; render the final
state on the server instead of hiding it with `x-cloak`; and test in Firefox
and Safari as well as Chrome.

## How the Go code is laid out

| Python | Go |
|---|---|
| `models.py`, `db.py` | `internal/store`: `models.go` (one struct per table), `times.go`, one file per concern for queries |
| `drinks.py`, `menu.py` | `internal/menu`: the drink taxonomy, rules, `Normalize`, `FormatDrink`, labels |
| `identity.py`, `users.py` | `internal/web/identity.go`, `internal/store/users.go` |
| `orders.py`, `rounds.py` | `internal/orders` |
| `sharing.py`, `joining.py` | `internal/sharing`, `internal/joining` |
| `stats*.py` | `internal/stats` |
| `main.py` | `internal/web/home.go` |
| `order_routes.py` | `internal/web/orders.go` |
| `join_page.py` | `internal/web/join.go` |
| `templates/*.html` | `internal/web/templates/`, same file names |
| `static/coffee.js`, `stats.js` | `internal/web/static/js/app.js`, `stats.js`, as `Alpine.data` components |

Each area registers its own routes from a function of its own
(`s.homeRoutes`, `s.orderRoutes`, `s.joinRoutes`, `s.statsRoutes`), so that
work on one area does not touch another's files.

## How parity is proved

1. **A fixture database.** `tools/parity/make_fixture.py` builds a database
   through the Python app's own code: a roster with every kind of drink, open,
   shared and advance orders, guests, rounds and drink history, with fixed
   ids. Production copies are used as well once they are available.
2. **The same cookie for both apps.** Because the Go app reads the Python
   cookies, `tools/parity` signs one `coffee_id` cookie per person and sends
   it to both. Both apps then serve the same person.
3. **Pages.** `tools/parity/pagediff.py` (from neverdrugs-go) fetches every
   page and fragment from both apps, as several people, on copies of the same
   database, and compares the visible text exactly and the structure after
   removing what the CSP rules change (`x-*`, `:`, `@`, `style`, `nonce`,
   `data-*`).
4. **Writes.** `tools/parity/scenarios.py` replays the same sequences of
   requests against both apps on copies of the same database, and compares
   each response, its status and `HX-*` headers, and the database afterwards,
   with times normalised.
5. **Behaviour.** The Python tests are translated alongside the code they
   cover.

## Stages

| # | Stage | Ports | Parity check |
|---|---|---|---|
| 0 | Foundations | schema, store, settings, identity and cookies, layout and static files, the menu | Store reads match Python's on the fixture; the menu's `normalize` and `format_drink` match Python's over every combination; a Python cookie opens the Go app as the same person |
| 1 | Home and people | `/`, onboarding, `/me/*`, `/people*`, `/logout`, the manifest and service worker | Page and write parity on the fixture |
| 2 | Orders | `/order*`, `/orders*`, the till summary, advance orders, rounds | Page and write parity |
| 3 | Sharing and joining | `/order/share*`, `/join*`, `/j/*`, join codes, places, QR codes | Page and write parity, including the old `join` cookie |
| 4 | Statistics | `/stats*` | Page parity, with the random draws seeded the same |
| 5 | The browser | every page under the CSP in Firefox, Safari and Chrome, at phone width | `e2e/browser_check.py` passes; screenshots compared by eye |
| 6 | Cut-over | image, `deploy/apps/caffeine/`, both server repos | Each server serves its own database from Go, with no difference reported for a week |

## Progress

- 2026-12-02: repository created from vps-app-template; kit v0.9.0; this plan
  written.
- 2026-12-02: Stage 4 (statistics) ported on branch `stage-4-stats`: every
  stats page check reports the same on the fixture and on sparse copies of it.
  The random draws are Python's own (a port of its Mersenne Twister).
- 2026-12-02: Stages 1 and 2 (home, people, orders, and the buyer's side of
  sharing) ported on branch `stage-1-2-orders`. Page and write parity pass
  apart from the buyer's poll, whose `hx-trigger` conditions htmx cannot
  evaluate under the CSP (the `x-poll` directive in `app.js` fires it).
  `internal/sharing` and `internal/joining` hold all of `sharing.py` and
  `joining.py` apart from the signed join cookie, so Stage 3 adds only the
  joiner's pages. Rebuild the fixture just before a parity run: the edit
  window checks depend on how long ago it was made.
- 2026-12-02: Stages 1, 2 and 4 merged into main. Two departures from Python
  that kitgate found: editing an unknown person's drink answers 404, not 403
  (an app 403 reads to kitgate as the router refusing), and a visitor who has
  not named themselves gets no order on sharing or opting out, where Python
  made one naming no one (foreign keys now refuse it). Template functions are
  registered through `addFunc`, which stops start-up on a duplicate name.
- 2026-12-02: Stage 3 (the joiner's pages: `/join`, `/j/<code>`,
  `/join/save/<code>`) ported on branch `stage-3-join`. Page and write parity
  pass on the fixture, including a device carrying the Python app's `join`
  cookie, apart from the joiner's poll, whose `hx-trigger` conditions htmx
  cannot evaluate under the CSP (`x-poll.visible` in `app.js` fires it, never
  while the tab is hidden, as before). Departures, none of them visible: the
  joined cookie is now `__Host-joined`, read from the old `join` cookie and
  written only when something changes, as before, so a page view never sets
  it; the guest form's joiner token is signed with a key derived from
  `DEVICE_KEY` rather than itsdangerous, so a form rendered by Python and sent
  after the move gets a fresh joiner id (a double tap across the move can
  add the drink twice); code attempts are counted per address from
  `secure.ClientAddr` (Caddy's last `X-Forwarded-For` entry), where uvicorn
  trusted the first; and writes to `/j/` must come from this site's origin, as
  the kit requires of every write. The parity harness now sends the cookies
  an app set together with the person's own (before, Python's were dropped
  once a person was named), maps the guests' random joiner ids, masks the
  guest form's joiner token and normalises absolute asset URLs.
- 2026-12-03: Stage 5 (the browser) on branch `stage-5-browser`.
  `e2e/browser_check.py` now drives the app's journeys on the parity fixture
  (onboarding and the drink builder's rules; the roster, the order and the
  till; a new person, a one-off and an edit; sharing, the QR code, a guest
  and a colleague joining by link, the buyer's poll and stopping sharing; an
  advance order's page, band, strip and closing time; both statistics pages
  and their components; the theme, privacy and 404) in Chromium, Firefox and
  WebKit at 1280 and 390 pixels, and passes with no CSP violation, console
  error or warning, failed request or sideways scroll. Screenshots in Firefox
  match the Python app's page for page. The one change it led to is the site
  footer, which the template adds and Python never had: it now has the
  page's gutter, muted links, and room above a phone's order bar. Playwright's
  own Firefox does not start on macOS 27, so the check drives the installed
  Firefox over WebDriver BiDi when it has to.
- 2026-12-03: Stage 5 browser check passes in Chromium, Firefox and WebKit at
  1280 and 390 px. Stage 6: cut over on RCH (rch-server-image c3e8f78) and MCH
  (mch-server-image 1b0d03d), image 3413878. Each server's deploy hook kept
  the Python database at `/data/pre-go/` on the volume; delete it after
  2027-01-03 if the Go app has run cleanly. `SECRET_KEY` stays in each
  server's secrets only for a rollback; `LEGACY_SECRET_KEY` can go after
  2027-12-03, when the old cookies have expired.
- 2026-12-03: The first change after the cut-over, and the first departure
  from the Python app by design. "Share this order" now shares at once (30
  minutes, eight drinks, no name, no place) with no dialog; `GET
  /order/share` is gone, and only "Plan an advance order" opens the form.
  The panel gains one place for every drink (`POST /order/location`, and
  under `/orders/{id}`), which overrides the place on drinks already added;
  an empty place clears it, leaving those drinks where they were. Parity
  runs now differ from the Python app on every shared panel, as expected.
