"""Drive caffeine in real browsers and fail on anything the CSP blocks.

Unit tests and the parity harness cannot show that htmx and Alpine work under
the app's Content Security Policy; a browser can. This script runs the app's
main journeys in Chromium, Firefox and WebKit, at desktop and phone width,
and fails on any CSP violation, console error or warning, page error, failed
request, unexpected non-2xx response, or a page that scrolls sideways.

It expects the parity fixture (tools/parity/make_fixture.py), whose seeded
people it names. With --fixture it builds the app, starts it on a copy of the
fixture with keys drawn for the run, and stops it afterwards:

    <py>/.venv/bin/python -I tools/parity/make_fixture.py <py> /tmp/fixture.db
    python3 e2e/browser_check.py --fixture /tmp/fixture.db

or, against an app already running on a copy of the fixture with PUBLIC_URL
set to the address given here:

    python3 e2e/browser_check.py --base http://localhost:8851

Every request carries Remote-Roles: user, as the gateway adds for the
hospital network. --engines and --widths narrow the run; --shots DIR saves
screenshots of the main pages.

Needs: pip install playwright && playwright install chromium firefox webkit.
Where Playwright's own Firefox will not start (it fails on some macOS
releases), the installed Firefox is driven over WebDriver BiDi instead; set
FIREFOX_PATH if it is not in /Applications.
"""

from __future__ import annotations

import argparse
import os
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request

from playwright.sync_api import Page, expect, sync_playwright

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
HEADERS = {"Remote-Roles": "user"}
WIDTHS = [1280, 390]
ENGINES = ["chromium", "firefox", "webkit"]
# People in the parity fixture (seeded, so the same every build).
BUYER = "Grace Rossi"  # an everyday order with lines and a one-off guest
TIMEOUT = 10_000

# Reports every CSP violation to the console, where the listeners below see
# it. Playwright injects init scripts outside the page's CSP.
CSP_LISTENER = """
document.addEventListener('securitypolicyviolation', (e) => {
  console.error('CSP violation: ' + e.violatedDirective + ' blocked ' + (e.blockedURI || 'inline') +
    ' at ' + (e.sourceFile || '') + ':' + (e.lineNumber || ''));
});
"""


class Watch:
    """Collects what goes wrong on every page of one browser context."""

    def __init__(self, label: str):
        self.label = label
        self.problems: list[str] = []
        self.expected_status: set[int] = set()
        self.step = "start"
        self.page: Page | None = None
        self.shooting = False

    def add(self, msg: str):
        self.problems.append(f"{self.label} [{self.step}]: {msg}")

    def attach(self, page: Page):
        self.page = page
        page.on("console", self._console)
        page.on("pageerror", self._pageerror)
        page.on("requestfailed", self._failed)
        page.on("response", self._response)

    def _pageerror(self, e):
        if self.shooting and "style-src-elem" in str(e):
            return  # Playwright's own screenshot style (see Run.shot)
        self.add(f"page error: {e}")

    def _console(self, m):
        if m.type in ("error", "warning"):
            text = m.text
            # The browser logs a response's status as well; _response judges those.
            if re.search(r"status of (4|5)\d\d|Failed to load resource", text) and not text.startswith("CSP"):
                return
            # Safari does not know interactive-widget, which the viewport tag
            # sets for Android's keyboard (as the Python app did), and says so.
            if 'Viewport argument key "interactive-widget" not recognized' in text:
                return
            if self.shooting and re.search(r"apply a stylesheet|style-src-elem", text):
                return
            self.add(f"console {m.type}: {text}")

    def _failed(self, r):
        failure = r.failure or ""
        # A navigation or poll cut short by the next one is not a fault.
        if any(s in failure for s in ("ERR_ABORTED", "NS_BINDING_ABORTED", "cancelled", "Load request cancelled")):
            return
        self.add(f"request failed: {r.method} {r.url} ({failure})")

    def _response(self, r):
        if r.status >= 400 and r.status not in self.expected_status:
            self.add(f"{r.status} for {r.request.method} {r.url}")


class Run:
    def __init__(self, browser, engine: str, width: int, base: str, shots: str | None):
        self.browser, self.engine, self.width, self.base, self.shots = browser, engine, width, base, shots
        self.watches: list[Watch] = []
        self.tag = f"{engine[:2]}{width}{secrets.token_hex(2)}"

    def context(self, name: str):
        ctx = self.browser.new_context(
            viewport={"width": self.width, "height": 900},
            extra_http_headers=HEADERS,
            base_url=self.base,
            permissions=["clipboard-read", "clipboard-write"] if self.engine == "chromium" else [],
        )
        ctx.set_default_timeout(TIMEOUT)
        ctx.add_init_script(CSP_LISTENER)
        page = ctx.new_page()
        w = Watch(f"{self.engine} {self.width}px {name}")
        w.attach(page)
        self.watches.append(w)
        return ctx, page, w

    def settle(self, page: Page, w: Watch):
        """Wait for htmx and the network to finish, then check the width."""
        page.wait_for_load_state("networkidle")
        for _ in range(100):  # wait_for_function evaluates a string, which the CSP refuses
            if not page.evaluate("() => !!document.querySelector('.htmx-request, .htmx-settling, .htmx-swapping')"):
                break
            page.wait_for_timeout(50)
        if page.evaluate("document.documentElement.scrollWidth > window.innerWidth + 1"):
            wide = page.evaluate("""() => [...document.querySelectorAll('body *')]
                .filter(e => e.getBoundingClientRect().right > window.innerWidth + 1 && e.offsetParent !== null)
                .slice(0, 3).map(e => e.tagName + '.' + e.className + '#' + e.id).join(', ')""")
            w.add(f"the page scrolls sideways at {page.url} ({wide})")

    def shot(self, page: Page, name: str):
        if not self.shots:
            return
        # A screenshot injects a <style> of Playwright's, which the CSP
        # refuses (WebKit reports it): not the app's doing, so not counted.
        w = next(wt for wt in self.watches if wt.page is page)
        w.shooting = True
        page.screenshot(path=os.path.join(self.shots, f"go-{self.engine}-{self.width}-{name}.png"), full_page=True,
                        caret="initial")
        page.wait_for_timeout(300)
        w.shooting = False

    def goto(self, page: Page, w: Watch, path: str, status: int = 200):
        resp = page.goto(path)
        if resp is None or resp.status != status:
            w.add(f"{path} answered {resp.status if resp else 'nothing'}, not {status}")
        self.settle(page, w)
        return resp

    def check(self, w: Watch, ok: bool, msg: str):
        if not ok:
            w.add(msg)

    # ------------------------------------------------------------ identity

    def onboard_new(self, page: Page, w: Watch, name: str):
        w.step = "onboarding"
        self.goto(page, w, "/")
        page.fill("#onboard-filter", name)
        page.get_by_role("button", name=re.compile("Create new")).click()
        page.wait_for_selector("#dash-header")
        self.settle(page, w)
        self.check(w, name in page.inner_text("#dash-header"), "the new name is not in the header")

    def claim(self, page: Page, w: Watch, name: str):
        w.step = f"claim {name}"
        self.goto(page, w, "/")
        page.fill("#onboard-filter", name)
        page.locator(".onboard-list li", has_text=name).get_by_role("button", name="That's me").click()
        page.get_by_role("button", name=f"I am {name}").click()
        page.wait_for_selector("#dash-header")
        self.settle(page, w)

    # ------------------------------------------------------------ journeys

    def drink_builder(self, page: Page, w: Watch):
        w.step = "drink builder"
        page.click("#drink-section button")
        form = page.locator("#drink-section form")
        form.wait_for()
        size = form.locator("fieldset", has=page.locator("legend", has_text="Size"))
        milk = form.locator("label", has=page.locator("select[name=milk]"))
        shots = form.locator("fieldset", has=page.locator("legend", has_text="Shots"))
        form.locator("select[name=base_id]").select_option("espresso")
        expect(size).to_be_hidden()
        expect(milk).to_be_hidden()
        expect(shots).to_be_visible()
        self.check(w, "no size" in form.inner_text(), "espresso's served note is missing")
        form.locator("select[name=base_id]").select_option("long_black")
        expect(milk).to_be_hidden()
        expect(size).to_be_visible()
        expect(shots).to_be_hidden()
        form.locator("select[name=base_id]").select_option("other")
        named = form.locator("input[name=drink_name]")
        expect(named).to_be_visible()
        expect(named).to_be_enabled()
        form.locator("select[name=base_id]").select_option("latte")
        expect(named).to_be_disabled()
        expect(milk).to_be_visible()
        expect(size).to_be_visible()
        size.get_by_label("Regular").check()
        form.locator("select[name=milk]").select_option("oat")
        self.shot(page, "drink-form")
        form.get_by_role("button", name="Save drink").click()
        expect(page.locator("#drink-section")).to_contain_text("Edit drink")
        self.settle(page, w)
        line = page.inner_text("#drink-section").lower()
        self.check(w, "latte" in line and "oat" in line and "regular" in line, f"the saved drink reads {line!r}")

    def roster_and_order(self, page: Page, w: Watch):
        w.step = "roster"
        roster = page.locator("#roster-picker")
        rows = roster.locator(".roster-list > li[id^=roster-]")
        page.fill("#roster-filter", "rossi")
        page.wait_for_timeout(200)
        visible = [t for t in rows.filter(visible=True).all_inner_texts() if t.strip()]
        self.check(w, visible and all("rossi" in t.lower() for t in visible), f"the filter shows {visible[:4]}")
        page.fill("#roster-filter", "zzzz-nobody")
        expect(roster.get_by_text("No matches")).to_be_visible()
        page.fill("#roster-filter", "")
        start = int(page.locator("#order-list").get_attribute("data-drinks") or 0)
        names = []
        for i in range(3):
            row = rows.filter(has=page.get_by_role("button", name=re.compile("^Add "))).filter(visible=True).first
            names.append(row.get_attribute("data-name"))
            row.get_by_role("button", name=re.compile("^Add ")).click()
            self.settle(page, w)
        till = page.locator("#till-summary textarea")
        expect(page.locator("#order-list")).to_contain_text(names[0])
        lines = till.input_value()
        self.check(w, len(lines.strip().splitlines()) >= 1, "the till summary is empty after adding three people")
        count = page.locator("#order-list").get_attribute("data-drinks")
        self.check(w, count == str(start + 3), f"the order has {count} drinks, not {start + 3}")
        # Remove one from the roster row.
        page.locator(f".roster-list li[data-name=\"{names[1]}\"]").get_by_role("button", name=re.compile("^Remove")).click()
        self.settle(page, w)
        expect(page.locator("#order-list")).not_to_contain_text(names[1])
        count = page.locator("#order-list").get_attribute("data-drinks")
        self.check(w, count == str(start + 2), f"after a removal the order has {count} drinks, not {start + 2}")
        w.step = "copy for the till"
        if self.width < 900:
            bar = page.locator(".order-bar")
            bar.click()
            page.wait_for_timeout(400)
        copy = page.locator("#till-summary").get_by_role("button", name=re.compile("Copy this order"))
        copy.click()
        expect(page.locator("#till-summary").get_by_text("Copied")).to_be_visible()
        self.shot(page, "dashboard")
        if self.width < 900:
            page.locator("#till-summary .sheet-change").click()
            page.wait_for_timeout(400)
        self.settle(page, w)
        return names

    def new_person_and_edit(self, page: Page, w: Watch):
        w.step = "new person"
        page.get_by_role("button", name="Add a person or a one-off order").click()
        dlg = page.locator("#new-person-slot dialog")
        expect(dlg).to_be_visible()
        name = f"New {self.tag}"
        dlg.locator("input[name=display_name]").fill(name)
        dlg.locator("select[name=base_id]").select_option("flat_white")
        dlg.get_by_role("button", name="Save and add to the order").click()
        expect(page.locator("#order-list")).to_contain_text(name)
        self.settle(page, w)
        self.check(w, not dlg.is_visible(), "the new person dialog stayed open")
        w.step = "one-off"
        page.get_by_role("button", name="Add a person or a one-off order").click()
        expect(dlg).to_be_visible()
        dlg.locator("input[name=display_name]").fill(BUYER)
        expect(dlg.locator(".taken-person")).to_be_visible()
        expect(dlg.get_by_role("button", name="Save and add to the order")).to_be_disabled()
        dlg.get_by_label("One-off order").check()
        expect(dlg.locator(".taken-person")).to_be_hidden()
        dlg.locator("select[name=base_id]").select_option("piccolo")
        dlg.get_by_role("button", name="Save and add to the order").click()
        self.settle(page, w)
        expect(page.locator("#order-list")).to_contain_text("iccolo")
        w.step = "edit a person"
        item = page.locator("#order-list li", has_text=name).first
        item.get_by_role("button", name=re.compile("Edit|Change")).click()
        form = page.locator("#order-section form")
        form.wait_for()
        form.locator("select[name=base_id]").select_option("cappuccino")
        form.get_by_role("button", name="Save changes").click()
        self.settle(page, w)
        expect(page.locator("#order-list li", has_text=name).first).to_contain_text("appuccino")

    def share(self, page: Page, w: Watch) -> str:
        """Shares the order and returns its join link."""
        w.step = "share at once"
        page.locator("#share-panel").get_by_role("button", name="Share this order").click()
        panel = page.locator("#share-panel.share-panel")
        expect(panel).to_be_visible()
        self.settle(page, w)
        self.check(w, not page.locator("#share-dialog dialog").is_visible(), "sharing opened a dialog")
        w.step = "share panel"
        qr = panel.locator(".share-qr svg")
        expect(qr).to_be_visible()
        box = qr.bounding_box()
        self.check(w, bool(box and box["width"] > 80 and box["height"] > 80), f"the QR code is {box}")
        self.check(w, bool(panel.locator(".qrline").get_attribute("d")), "the QR code has no path")
        url = panel.locator(".share-link").get_attribute("data-url") or ""
        self.check(w, "/j/" in url, f"the join link is {url!r}")
        panel.locator(".share-link").click()
        panel.locator(".share-link-only").click()
        if self.engine == "chromium":
            expect(panel.locator(".share-link")).to_contain_text("Copied")
        before = panel.locator(".share-stepper-value").inner_text()
        panel.get_by_role("button", name="Allow one more drink").click()
        expect(page.locator("#share-panel .share-stepper-value")).not_to_have_text(before)
        self.settle(page, w)
        self.shot(page, "shared")
        return url

    def set_place(self, page: Page, w: Watch):
        """One place for every drink, after colleagues chose their own."""
        w.step = "one place"
        self.goto(page, w, "/")
        panel = page.locator("#share-panel")
        form = panel.locator("form.share-place")
        expect(form).to_be_hidden()
        panel.get_by_role("button", name="Set one place for every drink").click()
        expect(form).to_be_visible()
        form.get_by_role("button", name="Cancel").click()
        expect(form).to_be_hidden()
        panel.get_by_role("button", name="Set one place for every drink").click()
        self.shot(page, "place-form")
        form.locator("input[name=location]").fill("Seminar room 2")
        form.get_by_role("button", name="Save place").click()
        expect(page.locator("#share-panel")).to_contain_text("Deliver to Seminar room 2")
        self.settle(page, w)
        expect(page.locator("#share-panel form.share-place")).to_be_hidden()
        expect(page.locator("#share-panel").get_by_role("button", name="Change the place")).to_be_visible()
        self.check(w, "PACU" not in page.locator("#order-section").inner_text(),
                   "a colleague's own place survived the order's place")
        self.shot(page, "place-set")

    def stop_sharing(self, page: Page, w: Watch):
        w.step = "stop sharing"
        panel = page.locator("#share-panel")
        dlg = panel.locator("dialog", has_text="The code and link will stop working")
        panel.get_by_role("button", name="Stop sharing").first.click()
        expect(dlg).to_be_visible()
        dlg.get_by_role("button", name="Keep sharing").click()
        expect(dlg).to_be_hidden()
        panel.get_by_role("button", name="Stop sharing").first.click()
        dlg.get_by_role("button", name="Stop sharing").click()
        expect(page.locator("#share-panel")).to_have_class(re.compile("share-start"))
        self.settle(page, w)

    def advance(self, page: Page, w: Watch):
        w.step = "plan an advance order"
        self.goto(page, w, "/")
        page.locator("#share-panel, #advance-orders").get_by_role("button", name=re.compile("Plan an advance order")).first.click()
        dlg = page.locator("#share-dialog dialog")
        expect(dlg).to_be_visible()
        dlg.locator("input[name=name]").fill(f"Advance {self.tag}")
        with page.expect_navigation():
            dlg.get_by_role("button", name="Plan this order").click()
        self.settle(page, w)
        self.check(w, re.search(r"/orders/[^/]+$", page.url) is not None, f"planning went to {page.url}")
        w.step = "advance order page"
        band = page.locator("#advance-band")
        strip = page.locator(".advance-strip")
        expect(band).to_be_visible()
        expect(strip).to_be_hidden()
        self.shot(page, "advance")
        page.evaluate("() => window.scrollTo(0, document.body.scrollHeight)")
        page.wait_for_timeout(500)
        if page.evaluate("() => document.documentElement.scrollHeight > window.innerHeight + 300"):
            expect(strip).to_be_visible()
            page.evaluate("() => window.scrollTo(0, 0)")
            expect(strip).to_be_hidden()
        w.step = "closing time"
        panel = page.locator("#share-panel")
        form = panel.locator("form.share-closing")
        panel.get_by_role("button", name="Change closing time").click()
        expect(form).to_be_visible()
        form.get_by_role("button", name="Cancel").click()
        expect(form).to_be_hidden()
        panel.get_by_role("button", name="Change closing time").click()
        value = form.locator("input[name=closes_at]").input_value()
        hour = int(value[11:13])
        later = value[:11] + f"{hour + 1:02d}" + value[13:] if hour < 23 else value
        form.locator("input[name=closes_at]").fill(later)
        form.get_by_role("button", name="Save closing time").click()
        self.settle(page, w)
        expect(page.locator("#share-panel form.share-closing")).to_be_hidden()
        closes = page.locator("#share-panel").get_attribute("data-closes")
        self.check(w, page.locator(".advance-closes [data-advance-closes]").inner_text() == closes,
                   "the band's closing time does not follow the panel's")
        w.step = "delete dialog"
        page.get_by_role("button", name="Delete order").click()
        expect(page.locator("#advance-band dialog")).to_be_visible()
        expect(page.locator("#advance-delete-body")).not_to_be_empty()
        self.settle(page, w)
        page.keyboard.press("Escape")
        expect(page.locator("#advance-band dialog")).to_be_hidden()

    def joiners(self, buyer: Page, bw: Watch, url: str):
        path = re.sub(r"^https?://[^/]+", "", url)
        # A guest, in a browser that has never used the app.
        ctx, page, w = self.context("guest")
        try:
            w.step = "join as a guest"
            self.goto(page, w, path)
            body = page.locator("#join-body")
            body.locator("#guest-name").fill(f"Guest {self.tag}")
            body.locator("select[name=base_id]").select_option("espresso")
            expect(body.locator("fieldset", has=page.locator("legend", has_text="Size"))).to_be_hidden()
            loc = body.locator("input[name=location]")
            sugg = body.locator(".join-field button.link-button")
            if sugg.count():
                sugg.first.click()
                self.check(w, loc.input_value() != "", "a suggested place did not fill the field")
            else:
                loc.fill("Theatre 9")
            body.get_by_role("button", name="Add my drink").click()
            expect(page.locator("#join-body .join-line")).to_have_count(1)
            self.settle(page, w)
            self.shot(page, "join-guest")
        finally:
            ctx.close()
        bw.step = "buyer's poll"
        try:
            expect(buyer.locator("#order-list")).to_contain_text(f"Guest {self.tag}", timeout=12_000)
        except AssertionError:
            bw.add("the buyer's page did not show the guest's drink within 12 seconds")
        self.settle(buyer, bw)
        # A colleague with a usual drink, in another browser.
        ctx, page, w = self.context("colleague")
        try:
            self.claim(page, w, "Kirra Silva")
            w.step = "join with my usual"
            self.goto(page, w, path)
            body = page.locator("#join-body")
            body.locator("input[name=location]").first.fill("Level 3 tearoom")
            body.get_by_role("button", name=re.compile("Add my usual drink")).click()
            expect(page.locator("#join-body .join-line")).to_have_count(1)
            self.settle(page, w)
            w.step = "change where to deliver"
            page.locator("#join-body").get_by_role("button", name=re.compile("where to deliver")).click()
            page.locator("#join-body form input[name=location]").fill("PACU")
            page.locator("#join-body").get_by_role("button", name="Save where to deliver").click()
            expect(page.locator("#join-body .join-line")).to_contain_text("PACU")
            self.settle(page, w)
            w.step = "remove my drink"
            page.locator("#join-body").get_by_role("button", name="Remove my drink").click()
            expect(page.locator("#join-body")).to_contain_text("removed")
            self.settle(page, w)
            self.shot(page, "join-removed")
        finally:
            ctx.close()

    def stats(self, page: Page, w: Watch):
        for path in ("/stats", "/stats?who=all"):
            w.step = path
            self.goto(page, w, path)
            page.evaluate("() => document.querySelectorAll('.story').forEach(s => s.scrollIntoView())")
            page.wait_for_timeout(300)
            page.evaluate("() => window.scrollTo(0, 0)")
            segs = page.evaluate("""() => [...document.querySelectorAll('.print-seg')].map(e => [
                e.getBoundingClientRect().width, e.offsetLeft])""")
            self.check(w, len(segs) > 5, f"only {len(segs)} bar segments")
            self.check(w, all(s[0] > 0 for s in segs), "a bar segment has no width")
            self.check(w, sum(1 for s in segs if s[1] > 0) > len(segs) // 3, "the bar segments all sit at the left")
            bits = page.evaluate("() => [...document.querySelectorAll('[data-w]')].filter(e => getComputedStyle(e).display !== 'none').map(e => e.getBoundingClientRect().width)")
            self.check(w, not bits or any(b > 0 for b in bits), "the bits bars have no width")
            ticks = page.evaluate("() => [...document.querySelectorAll('span[data-left]')].map(e => e.offsetLeft)")
            self.check(w, not ticks or len(set(ticks)) > 1, "the axis labels all sit in one place")
            w.step = f"{path} tooltip"
            seg = page.locator(".print-seg").first
            seg.scroll_into_view_if_needed()
            seg.hover()
            tip = page.locator(".chart-tip")
            expect(tip).to_be_visible()
            self.check(w, tip.inner_text().strip() != "", "the tooltip is empty")
            w.step = f"{path} contents bar"
            nav = page.locator(".stats-nav a")
            if nav.count() > 2:
                nav.nth(2).click()
                page.wait_for_timeout(600)
            w.step = f"{path} unusual drink"
            form = page.locator("form.unusual-controls")
            form.scroll_into_view_if_needed()
            before = page.locator("#unusual-result").inner_text()
            form.locator("select[name=base_id]").select_option("espresso")
            expect(form.locator("fieldset", has=page.locator("legend", has_text="Size"))).to_be_hidden()
            expect(page.locator("#unusual-result")).not_to_have_text(before)
            self.settle(page, w)
            w.step = f"{path} randomise"
            rnd = page.locator("#randomise")
            if rnd.count():
                head = rnd.locator("h3").inner_text()
                rnd.get_by_role("button", name="Allocate again").click()
                expect(page.locator("#randomise h3")).not_to_have_text(head)
                self.settle(page, w)
                page.wait_for_timeout(1500)  # the bars grow in
                bars = page.evaluate("() => [...document.querySelectorAll('#randomise rect.bar')].map(r => r.getBoundingClientRect().height)")
                self.check(w, not bars or any(b > 0 for b in bars), "the randomisation bars have no height")
            w.step = f"{path} pairs"
            tabs = page.locator("#pairs [role=tab]")
            if tabs.count() > 1:
                tabs.nth(1).click()
                expect(tabs.nth(1)).to_have_attribute("aria-selected", "true")
                expect(tabs.nth(0)).to_have_attribute("aria-selected", "false")
                key = tabs.nth(1).get_attribute("data-key")
                first = tabs.nth(0).get_attribute("data-key")
                expect(page.locator(f"#pairs [role=tabpanel][data-key='{key}']")).to_be_visible()
                expect(page.locator(f"#pairs [role=tabpanel][data-key='{first}']")).to_be_hidden()
            w.step = f"{path} bayes"
            bayes = page.locator(".bayes")
            if bayes.count():
                bayes.scroll_into_view_if_needed()
                text = bayes.locator(".bayes-result").inner_text()
                curve = bayes.locator(".post-curve").get_attribute("d")
                self.check(w, bool(curve), "the posterior curve is not drawn")
                bayes.locator("input[type=range]").fill("0.05")
                expect(bayes.locator(".bayes-result")).not_to_have_text(text)
                self.check(w, bayes.locator(".post-curve").get_attribute("d") != curve, "the curve did not move")
            self.settle(page, w)
            self.shot(page, "stats" if path == "/stats" else "stats-all")

    def misc(self, page: Page, w: Watch):
        w.step = "theme"
        self.goto(page, w, "/")
        theme = "() => document.documentElement.dataset.theme || ''"
        seen = {page.evaluate(theme)}
        for _ in range(3):
            page.locator("[data-theme-toggle]").first.click()
            seen.add(page.evaluate(theme))
        self.check(w, len(seen) >= 2, f"the theme button does not change the theme ({seen})")
        w.step = "privacy"
        self.goto(page, w, "/privacy")
        self.check(w, "privacy" in page.inner_text("main").lower(), "the privacy page is empty")
        w.step = "404"
        w.expected_status.add(404)
        self.goto(page, w, f"/no-such-page-{self.tag}", status=404)
        w.expected_status.discard(404)
        self.shot(page, "404")
        w.step = "join with a code"
        self.goto(page, w, "/join")


def serve(fixture: str):
    tmp = tempfile.mkdtemp(prefix="caffeine-browser-")
    db = os.path.join(tmp, "app.db")
    shutil.copy(fixture, db)
    binary = os.path.join(tmp, "caffeine")
    subprocess.run(["go", "build", "-o", binary, "./cmd/server"], cwd=REPO, check=True)
    port = 8851
    base = f"http://localhost:{port}"
    env = dict(os.environ, SQLITE_PATH=db, SNAPSHOT_PATH=db + ".snapshot", PUBLIC_URL=base,
               LISTEN_ADDR=f"127.0.0.1:{port}", LEGACY_SECRET_KEY=secrets.token_urlsafe(32),
               DEVICE_KEY=secrets.token_hex(32), APP_NAME="caffeine@RCH")
    log = open(os.path.join(tmp, "app.log"), "w")
    proc = subprocess.Popen([binary], cwd=REPO, env=env, stdout=log, stderr=subprocess.STDOUT)
    for _ in range(100):
        try:
            urllib.request.urlopen(base + "/healthz", timeout=1)
            return base, proc, tmp
        except Exception:
            time.sleep(0.1)
    proc.terminate()
    raise SystemExit(f"the app did not start; see {log.name}")


def launch(p, engine: str):
    """The engine's browser. Firefox is Playwright's own build where it
    starts, and otherwise the installed Firefox through WebDriver BiDi
    (FIREFOX_PATH, or the usual place on a Mac)."""
    if engine != "firefox":
        return getattr(p, engine).launch()
    stock = os.environ.get("FIREFOX_PATH", "/Applications/Firefox.app/Contents/MacOS/firefox")
    try:
        return p.firefox.launch(timeout=20_000)
    except Exception:
        if not os.path.exists(stock):
            raise
    print(f"Playwright's Firefox did not start; using {stock} through WebDriver BiDi", file=sys.stderr)
    return p.firefox.launch(channel="moz-firefox", executable_path=stock)


# The journeys, in order. Each one that fails stops there and is reported;
# the next still runs. A journey takes the run, the buyer's page and watch,
# and the state the journeys before it left.
def j_order(r, page, w, state):
    r.onboard_new(page, w, f"Tester {r.tag}")
    r.drink_builder(page, w)
    r.roster_and_order(page, w)
    r.new_person_and_edit(page, w)


def j_share(r, page, w, state):
    r.goto(page, w, "/")
    url = r.share(page, w)
    r.joiners(page, w, url)
    r.set_place(page, w)
    r.stop_sharing(page, w)


def j_advance(r, page, w, state):
    r.advance(page, w)


def j_stats(r, page, w, state):
    r.stats(page, w)


def j_misc(r, page, w, state):
    ctx, p2, w2 = r.context("visitor")
    try:
        r.misc(p2, w2)
    finally:
        ctx.close()


JOURNEYS = {"order": j_order, "share": j_share, "advance": j_advance, "stats": j_stats, "misc": j_misc}


def run_engine(p, engine: str, widths: list[int], base: str, shots: str | None, only: list[str]) -> list[str]:
    browser = launch(p, engine)
    problems = []
    try:
        for width in widths:
            r = Run(browser, engine, width, base, shots)
            ctx, page, w = r.context("buyer")
            state: dict = {}
            try:
                for name, journey in JOURNEYS.items():
                    if only and name not in only and name != "order":
                        continue
                    try:
                        journey(r, page, w, state)
                    except Exception as e:  # a failed journey stops there, not the others
                        w.add(f"{name} stopped: {str(e).splitlines()[0]}")
                        if shots:
                            page.screenshot(path=os.path.join(shots, f"fail-{engine}-{width}-{name}.png"), full_page=True)
            finally:
                ctx.close()
            for wt in r.watches:
                problems += wt.problems
            print(f"{engine} {width}px: {sum(len(wt.problems) for wt in r.watches)} problems", file=sys.stderr)
    finally:
        browser.close()
    return problems


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://localhost:8851")
    ap.add_argument("--fixture")
    ap.add_argument("--engines", default=",".join(ENGINES))
    ap.add_argument("--widths", default=",".join(map(str, WIDTHS)))
    ap.add_argument("--shots")
    ap.add_argument("--only", default="")
    args = ap.parse_args()
    proc = tmp = None
    base = args.base.rstrip("/")
    if args.fixture:
        base, proc, tmp = serve(args.fixture)
    if args.shots:
        os.makedirs(args.shots, exist_ok=True)
    only = [s for s in args.only.split(",") if s]
    problems = []
    try:
        with sync_playwright() as p:
            for engine in args.engines.split(","):
                problems += run_engine(p, engine, [int(x) for x in args.widths.split(",")], base, args.shots, only)
    finally:
        if proc:
            proc.terminate()
            proc.wait(timeout=10)
            shutil.rmtree(tmp, ignore_errors=True)
    for line in problems:
        print("FAIL", line)
    if problems:
        sys.exit(1)
    print("ok")


if __name__ == "__main__":
    main()
