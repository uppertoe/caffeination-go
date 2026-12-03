// Caffeine's behaviour: Alpine components and directives, and the page-wide
// listeners. The page's Content Security Policy runs no inline script, so
// every behaviour lives here (or in another file under static/js/), and
// templates name a component (x-data="name") rather than writing code.
// Attributes name a property or call a method of the component, nothing
// more. Data the Python templates wrote into inline JSON arrives in data-
// attributes, read when a component starts. Each area of the app adds its
// components inside an alpine:init listener.

// The header's theme button: cycleTheme() is defined by the theme resolver
// in layout.html, which runs before first paint.
document.addEventListener("click", (e) => {
  if (e.target.closest("[data-theme-toggle]") && window.cycleTheme) window.cycleTheme();
});

// A data- attribute as JSON, or the fallback when it is missing or broken.
const dataJSON = (el, name, fallback) => {
  const raw = el.dataset[name];
  if (!raw) return fallback;
  try { return JSON.parse(raw); } catch (_) { return fallback; }
};

// Copy own properties, getters included, from source onto target.
const mix = (target, source) => Object.defineProperties(target, Object.getOwnPropertyDescriptors(source));

// The drink builder's state and rules (_drink_fields.html), shared by the
// drink form, the person editor and the new person form.
const drinkFields = (el) => {
  const initial = dataJSON(el, "initial", {});
  return {
    rules: dataJSON(el, "rules", {}),
    baseId: initial.baseId || "latte",
    temp: initial.temp || "hot",
    size: initial.size || "small",
    milk: initial.milk || "full_cream",
    strength: initial.strength || "regular",
    sweetener: initial.sweetener || "none",
    length: initial.length || "short",
    notes: initial.notes || "",
    get rule() { return this.rules[this.baseId] || {}; },
    get notNamed() { return !this.rule.named; },
    get hasShots() { return (this.rule.shotChoices || []).length > 0; },
    get hasTemp() { return !!(this.rule.allowsIced || this.rule.allowsExtraHot); },
    get needsMilk() { return this.rule.milkPolicy === "required"; },
    onBaseChange() {
      const r = this.rule;
      if (r.sized && r.defaultSize && ["small", "regular", "large"].indexOf(this.size) === -1) {
        this.size = r.defaultSize;
      }
      if ((this.temp === "iced" && !r.allowsIced) || (this.temp === "extra_hot" && !r.allowsExtraHot)) this.temp = "hot";
      if (!r.allowsStrength) this.strength = "regular";
    },
    watchBase() { this.$watch("baseId", () => this.onBaseChange()); },
  };
};

const registerWorker = () => {
  if (navigator.serviceWorker) navigator.serviceWorker.register("/sw.js").catch(() => {});
};

document.addEventListener("alpine:init", () => {
  const Alpine = window.Alpine;

  /* Onboarding (_onboard.html): the list of names filtered as one is
     typed, and the card that confirms who you are. */
  Alpine.data("onboard", function () {
    const el = this.$el;
    const confirm = dataJSON(el, "confirm", null);
    return {
      query: el.dataset.query || "",
      users: dataJSON(el, "users", []).map((u) => ({ ...u, suffix: u.drink_line ? " — " + u.drink_line : "" })),
      confirming: null,
      typedTaken: false,
      init() {
        if (confirm) {
          this.confirming = this.users.find((u) => u.id === confirm.id) || null;
          this.typedTaken = !!this.confirming;
        }
      },
      get q() { return this.query.trim(); },
      get filtered() {
        const needle = this.q.toLowerCase();
        if (!needle) return this.users;
        return this.users.filter((u) => u.display_name.toLowerCase().includes(needle));
      },
      get hasExact() {
        const needle = this.q.toLowerCase();
        return this.users.some((u) => u.display_name.toLowerCase() === needle);
      },
      get hasResults() { return this.filtered.length > 0; },
      get noMatches() { return !!this.q && this.filtered.length === 0 && this.users.length > 0; },
      get canCreate() { return !!this.q && !this.hasExact; },
      get nobody() { return !this.q && this.users.length === 0; },
      get confirmOpen() { return !!this.confirming; },
      get confirmTitle() {
        const c = this.confirming;
        if (!c) return "";
        return this.typedTaken ? c.display_name + " is already on the list." : "Continue as " + c.display_name;
      },
      get confirmName() { return this.confirming ? this.confirming.display_name : ""; },
      get confirmDrink() {
        return this.confirming ? (this.confirming.drink_line || "No usual drink yet") : "";
      },
      get confirmDrinkClass() { return { "is-missing": !(this.confirming && this.confirming.drink_line) }; },
      get claimLabel() { return this.confirming ? "I am " + this.confirming.display_name : ""; },
      choose(u) { this.confirming = u; this.typedTaken = false; },
      cancel() { this.confirming = null; },
      claim() {
        if (!this.confirming) return;
        window.htmx.ajax("POST", "/onboard/claim/" + this.confirming.id, { target: "#app", swap: "innerHTML" });
      },
    };
  });

  /* A scrolling list with fades at the edges that have more to show, and a
     "scroll for more" button. refresh is an effect: it reads what the list
     depends on (the onboarding filter, or the roster's filter and inactive
     toggle, from the enclosing component), then measures. */
  Alpine.data("scrollShadow", () => ({
    moreAbove: false,
    moreBelow: false,
    update() {
      const el = this.$refs.list;
      if (!el) return;
      this.moreAbove = el.scrollTop > 4;
      this.moreBelow = el.scrollTop + el.clientHeight < el.scrollHeight - 4;
    },
    refresh() {
      void this.filtered;
      void this.q;
      void this.showInactive;
      this.$nextTick(() => this.update());
    },
    get shadowClass() { return { "fade-top": this.moreAbove, "fade-bottom": this.moreBelow }; },
    scrollMore() {
      const list = this.$refs.list;
      if (list) list.scrollBy({ top: list.clientHeight * 0.8, behavior: "smooth" });
    },
  }));

  /* The dashboard header: the Delete dialog, whose card is fetched as it
     opens. */
  Alpine.data("dashHeader", () => ({
    confirmingDelete: false,
    askDelete() { this.confirmingDelete = true; },
    cancelDelete() { this.confirmingDelete = false; },
  }));

  /* The drink form and the person editor. */
  Alpine.data("drinkForm", function () {
    return mix(drinkFields(this.$el), { init() { this.watchBase(); } });
  });

  /* "Add someone to the order": a drink form in a dialog, with the check of
     the name against the roster as it is typed. */
  Alpine.data("newPerson", function () {
    const el = this.$el;
    return mix(drinkFields(el), {
      open: el.dataset.open === "true",
      name: el.dataset.name || "",
      oneOff: el.dataset.oneOff === "true",
      existing: dataJSON(el, "existing", {}),
      orderBase: el.dataset.orderBase || "/order",
      init() { this.watchBase(); },
      get cleanName() { return this.name.trim(); },
      get taken() {
        const n = this.cleanName.toLowerCase();
        return (n && this.existing[n]) || null;
      },
      get nameTaken() { return !this.oneOff && !!this.taken; },
      get notOneOff() { return !this.oneOff; },
      get ariaInvalid() { return this.nameTaken ? "true" : null; },
      get takenName() { return this.taken ? this.taken.name : ""; },
      get takenDrink() { return this.taken ? (this.taken.drink || "No usual drink yet") : ""; },
      get takenDrinkClass() { return { "is-missing": !(this.taken && this.taken.drink) }; },
      get addTakenLabel() { return this.taken ? "Add " + this.taken.name + " to the order" : ""; },
      show() { this.open = true; },
      close() { this.open = false; },
      addTaken() {
        if (!this.taken) return;
        window.htmx.ajax("POST", this.orderBase + "/add/" + this.taken.id, { target: "#order-section", swap: "outerHTML" });
        this.open = false;
        this.name = "";
      },
    });
  });

  /* "Clear the order", confirmed in a dialog. */
  Alpine.data("orderClear", () => ({
    clearing: false,
    ask() { this.clearing = true; },
    cancel() { this.clearing = false; },
  }));

  /* The till summary: copying it, sizing its text to fit, and the sheet it
     becomes on a phone. */
  Alpine.data("tillSummary", () => ({
    copied: false,
    open: false,
    timer: null,
    init() {
      this.$nextTick(() => this.fit());
      this.onResize = () => { clearTimeout(this.timer); this.timer = setTimeout(() => this.fit(), 100); };
      window.addEventListener("resize", this.onResize);
    },
    destroy() { window.removeEventListener("resize", this.onResize); },
    fit() {
      const t = this.$refs.tillText;
      if (!t) return;
      t.style.height = "auto";
      t.style.height = t.scrollHeight + 2 + "px";
    },
    get notCopied() { return !this.copied; },
    get sheetClass() { return { "is-open": this.open }; },
    get expanded() { return this.open.toString(); },
    copy() {
      const t = this.$refs.tillText;
      if (!t || !navigator.clipboard) return;
      navigator.clipboard.writeText(t.value).then(() => {
        this.copied = true;
        setTimeout(() => { this.copied = false; }, 1500);
      });
    },
    toggle() { this.open = !this.open; },
    close() { this.open = false; },
  }));

  /* The roster: its filter and the collapsed inactive group. Rows show or
     hide through x-roster-match. */
  Alpine.data("rosterPicker", function () {
    const el = this.$el;
    return {
      q: "",
      showInactive: false,
      names: dataJSON(el, "names", []),
      inactive: dataJSON(el, "inactive", []),
      get searching() { return this.q.trim().length > 0; },
      get noMatches() {
        const needle = this.q.trim().toLowerCase();
        return !!needle && this.names.concat(this.inactive).every((n) => !n.includes(needle));
      },
      get showExpand() { return !this.showInactive && !this.searching && this.inactive.length > 0; },
      get inactiveCount() { return String(this.inactive.length); },
      get inactiveNoun() { return this.inactive.length === 1 ? "person" : "people"; },
      expand() { this.showInactive = true; },
      openNewPerson() { this.$dispatch("open-new-person"); },
    };
  });

  /* A roster row is shown when its name matches the filter; an inactive
     row also needs the group open or a search under way. */
  Alpine.directive("roster-match", (el, _binding, { effect }) => {
    const data = Alpine.$data(el);
    const name = (el.dataset.name || "").toLowerCase();
    const inactive = el.classList.contains("inactive-row");
    effect(() => {
      const needle = (data.q || "").trim().toLowerCase();
      const match = !needle || name.includes(needle);
      const shown = inactive ? (data.showInactive || needle.length > 0) && match : match;
      el.style.display = shown ? "" : "none";
    });
  });

  /* The sharing panel: changing an advance order's closing time, the one
     place for every drink, and stopping sharing. One form at a time; the links hide while
     either is open. */
  Alpine.data("sharePanel", function () {
    return {
      changing: this.$el.dataset.changing === "true",
      placing: false,
      get notChanging() { return !this.changing && !this.placing; },
      startChange() { this.changing = true; this.placing = false; },
      stopChange() { this.changing = false; },
      startPlace() { this.placing = true; this.changing = false; },
      stopPlace() { this.placing = false; },
      // Stopping sharing, from the × or the button at the foot, asks first.
      stopping: false,
      askStop() { this.stopping = true; },
      cancelStop() { this.stopping = false; },
    };
  });

  /* Stopping sharing, confirmed in a dialog. */
  /* Replacing the code, confirmed in a dialog. */
  Alpine.data("shareReplace", () => ({
    confirming: false,
    ask() { this.confirming = true; },
    cancel() { this.confirming = false; },
  }));

  /* The invitation: on a phone, the phone's own share sheet; elsewhere, the
     sentence and the link copied. */
  Alpine.data("shareLink", function () {
    const el = this.$el;
    return {
      copied: false,
      sheet: !!navigator.share && window.matchMedia("(pointer: coarse)").matches,
      url: el.dataset.url || "",
      title: el.dataset.title || "",
      text: el.dataset.text || "",
      get showCopy() { return !this.sheet && !this.copied; },
      get showCopied() { return !this.sheet && this.copied; },
      share() {
        const { title, text, url } = this;
        if (this.sheet) {
          navigator.share(title ? { title, text, url } : { text, url }).catch(() => {});
          return;
        }
        if (!navigator.clipboard) return;
        navigator.clipboard.writeText(text + "\n" + url).then(() => {
          this.copied = true;
          setTimeout(() => { this.copied = false; }, 2000);
        });
      },
    };
  });

  /* The bare link, for an email or a calendar invite. */
  Alpine.data("linkOnly", function () {
    return {
      copied: false,
      url: this.$el.dataset.url || "",
      get notCopied() { return !this.copied; },
      get label() { return this.copied ? "Link copied" : "Copy the link only"; },
      copy() {
        if (!navigator.clipboard) return;
        navigator.clipboard.writeText(this.url).then(() => {
          this.copied = true;
          setTimeout(() => { this.copied = false; }, 2000);
        });
      },
    };
  });

  /* The notify control in the sharing panel. */
  Alpine.data("caffeineNotify", () => ({
    supported: "Notification" in window,
    permission: "Notification" in window ? Notification.permission : "denied",
    init() {
      if (this.supported && this.permission === "granted") registerWorker();
    },
    get canAsk() { return this.permission === "default"; },
    get granted() { return this.permission === "granted"; },
    get denied() { return this.permission === "denied"; },
    ask() {
      Promise.resolve(Notification.requestPermission()).then((p) => {
        this.permission = p;
        if (p === "granted") registerWorker();
      });
    },
  }));

  /* The sharing and planning dialog. */
  Alpine.data("shareDialog", function () {
    return {
      open: true,
      when: this.$el.dataset.when || "soon",
      get chosen() { return this.when === "chosen"; },
      get notChosen() { return this.when !== "chosen"; },
      close() { this.open = false; },
    };
  });

  /* The advance order's band: its Delete dialog. */
  Alpine.data("advanceBand", () => ({
    deleting: false,
    askDelete() { this.deleting = true; },
    cancelDelete() { this.deleting = false; },
  }));

  /* The joiner's page (_join_body.html). Every join component can fill
     the location field from a suggested place, and tracks whether the
     server could be reached. */
  const joinParts = () => ({
    offline: false,
    suggest(e) {
      const button = e && e.currentTarget;
      const field = button && button.closest(".join-field");
      const input = field && field.querySelector('input[name="location"]');
      if (input) input.value = button.dataset.place || "";
    },
    goneOffline() { this.offline = true; },
    backOnline() { this.offline = false; },
  });

  /* The page body: buttons outside a form (remove, change, the poll) show
     the page's own offline note. */
  Alpine.data("joinBody", () => mix(joinParts(), {
    sendError(e) { if (!(e.target && e.target.closest && e.target.closest("form"))) this.offline = true; },
    afterRequest(e) { if (e.detail && e.detail.successful) this.offline = false; },
  }));

  /* "Add my usual drink" and the delivery form. */
  Alpine.data("joinForm", joinParts);

  /* The joiner's drink builder: the drink fields with an offline note. */
  Alpine.data("joinBuilder", function () {
    return mix(mix(drinkFields(this.$el), joinParts()), { init() { this.watchBase(); } });
  });

  /* The code field, kept in capitals and letters as it is typed. */
  const codeParts = (el) => ({
    code: el.dataset.code || "",
    tidy() { this.code = this.code.toUpperCase().replace(/[^A-Z ]/g, ""); },
  });
  Alpine.data("joinCode", function () { return codeParts(this.$el); });

  /* The home page's join dialog. */
  Alpine.data("joinDialog", function () {
    return mix(codeParts(this.$el), { open: true, close() { this.open = false; } });
  });

  /* The buyer's poll (the element's hx-get), fired as the Python app's
     hx-trigger did: every 5 seconds while the tab is visible, every 20
     while it is not, and at once when the tab comes back. htmx cannot
     evaluate hx-trigger's conditions under the CSP, so the timing is here.
     x-poll.visible (the joiner's page) never fires while the tab is
     hidden. */
  Alpine.directive("poll", (el, { modifiers }, { cleanup }) => {
    let last = Date.now();
    const fire = () => { last = Date.now(); window.htmx.trigger(el, "poll"); };
    const tick = setInterval(() => {
      const visible = document.visibilityState === "visible";
      if (!visible && modifiers.includes("visible")) return;
      if (Date.now() - last >= (visible ? 5000 : 20000) - 250) fire();
    }, 1000);
    const onVisible = () => { if (document.visibilityState === "visible") fire(); };
    document.addEventListener("visibilitychange", onVisible);
    cleanup(() => {
      clearInterval(tick);
      document.removeEventListener("visibilitychange", onVisible);
    });
  });

  /* x-keyboard-fit — keep a filterable list visible above the on-screen
     keyboard. Put it on the <ul> that a type="search" input in the same
     <article> filters. On touch devices, while that input has focus, the
     page scrolls so the input sits at the top of the visible area (only
     when the focus came from a tap), the list's max-height shrinks to what
     is left above the keyboard, and the page gains bottom padding equal to
     the keyboard's height. Everything is undone on blur, and on desktop the
     directive does nothing. */
  Alpine.directive("keyboard-fit", (list, _binding, { cleanup }) => {
    const vv = window.visualViewport;
    const article = list.closest("article");
    const input = article && article.querySelector('input[type="search"]');
    if (!vv || !input || !window.matchMedia("(pointer: coarse)").matches) return;

    const MARGIN = 8;
    const MIN_HEIGHT = 128;
    const cssMax = parseFloat(getComputedStyle(list).maxHeight) || Infinity;
    let tapped = false;
    let timers = [];

    const focused = () => document.activeElement === input;
    const notifyScroll = () => list.dispatchEvent(new Event("scroll"));

    const reset = () => {
      list.style.maxHeight = "";
      document.body.style.paddingBottom = "";
      notifyScroll();
    };

    const fit = () => {
      if (!focused()) { reset(); return; }
      const covered = Math.max(0, window.innerHeight - vv.height - vv.offsetTop);
      document.body.style.paddingBottom = covered ? covered + "px" : "";
      if (tapped) {
        const delta = input.getBoundingClientRect().top - vv.offsetTop - MARGIN;
        if (Math.abs(delta) > 2) window.scrollBy(0, delta);
      }
      const visibleBottom = vv.offsetTop + vv.height;
      const room = visibleBottom - list.getBoundingClientRect().top - MARGIN;
      list.style.maxHeight = Math.min(cssMax, Math.max(MIN_HEIGHT, room)) + "px";
      notifyScroll();
    };

    const schedule = () => {
      timers.forEach(clearTimeout);
      timers = [setTimeout(fit, 60), setTimeout(fit, 400)];
    };

    const onPointerDown = () => { tapped = true; };
    const onFocus = () => schedule();
    const onBlur = () => { tapped = false; timers.forEach(clearTimeout); setTimeout(fit, 0); };
    const onViewport = () => { if (focused()) fit(); };

    input.addEventListener("pointerdown", onPointerDown);
    input.addEventListener("focus", onFocus);
    input.addEventListener("blur", onBlur);
    vv.addEventListener("resize", onViewport);
    vv.addEventListener("scroll", onViewport);

    cleanup(() => {
      timers.forEach(clearTimeout);
      input.removeEventListener("pointerdown", onPointerDown);
      input.removeEventListener("focus", onFocus);
      input.removeEventListener("blur", onBlur);
      vv.removeEventListener("resize", onViewport);
      vv.removeEventListener("scroll", onViewport);
      document.body.style.paddingBottom = "";
    });
  });
});

/* Positions the Python templates wrote in style attributes: the
   headline's segments and labels carry them in data- attributes. */
const placeSegments = (root) => {
  (root || document).querySelectorAll("[data-left]").forEach((el) => {
    el.style.left = el.dataset.left + "%";
    if (el.dataset.width) el.style.width = el.dataset.width + "%";
    if (el.dataset.maxWidth) el.style.maxWidth = el.dataset.maxWidth + "%";
  });
};
document.addEventListener("DOMContentLoaded", () => placeSegments());
document.addEventListener("htmx:afterSettle", (e) => placeSegments(e.target));

/* Optimistic order changes: a roster row turns selected (or back) and a row
   in "Your order" fades out the moment its button is tapped, rather than
   after the round trip. If the server cannot be reached (no response, or a
   5xx while it restarts), the change is kept, the row is marked unsaved and
   the change is retried until the server answers again; while anything is
   unsaved, every further tap is queued the same way. After about a minute
   without a response the rows are put back and the till summary says so. A
   refusal from the server (4xx) is undone straight away. */
(() => {
  const GIVE_UP_MS = 60000;
  const rosterButton = (el) => el.closest?.(".roster-list li button[hx-post]");
  const orderButton = (el) => el.closest?.('#order-list li button[hx-post^="/order/remove/"]');
  const rosterRow = (id) => document.getElementById(`roster-${id}`);
  const listRow = (id) =>
    document.querySelector(`#order-list li button[hx-post^="/order/remove/${id}?"]`)?.closest("li");
  const idOf = (button) => button.getAttribute("hx-post").match(/\/order\/(?:add|remove)\/([^/?]+)/)[1];

  const unsaved = new Map(); // person id -> wanted in the order
  let since = 0;
  let timer = null;
  let delay = 0;
  let flushing = false;
  let sending = null;

  const savedIn = (li) => !!li.querySelector('button[hx-post^="/order/remove/"]');
  const wantedIn = (li) => li.classList.contains("is-selected");

  const show = (li, selected) => {
    li.classList.toggle("is-selected", selected);
    const button = li.querySelector("button[hx-post]");
    if (button) button.textContent = selected ? "Remove" : "Add";
  };

  const note = () => document.documentElement.classList.toggle("has-unsaved", unsaved.size > 0);

  const mark = () => {
    for (const [id, wanted] of unsaved) {
      const li = rosterRow(id);
      if (li) { show(li, wanted); li.classList.add("is-unsaved"); }
      listRow(id)?.classList.toggle("is-leaving", !wanted);
    }
    note();
  };

  const track = (id) => {
    const li = rosterRow(id);
    if (!li) return;
    li.classList.remove("is-pending");
    const wanted = wantedIn(li);
    if (wanted !== savedIn(li) || id === sending) {
      if (!unsaved.size) { since = Date.now(); delay = 0; }
      unsaved.set(id, wanted);
    } else {
      unsaved.delete(id);
      li.classList.remove("is-unsaved");
      listRow(id)?.classList.remove("is-leaving");
    }
    mark();
    schedule();
  };

  const schedule = (failed = false) => {
    clearTimeout(timer);
    if (!unsaved.size || flushing) return;
    if (failed || !delay) delay = Math.min(delay ? delay * 2 : 1000, 8000);
    timer = setTimeout(flush, delay);
  };

  const giveUp = () => {
    for (const id of unsaved.keys()) {
      const li = rosterRow(id);
      if (li) { show(li, savedIn(li)); li.classList.remove("is-unsaved"); }
      listRow(id)?.classList.remove("is-leaving");
    }
    unsaved.clear();
    note();
    document.documentElement.classList.add("save-failed");
  };

  const flush = async () => {
    flushing = true;
    let failed = false;
    try {
      for (const [id, wanted] of [...unsaved]) {
        const li = rosterRow(id);
        if (!li || wanted === savedIn(li)) { li?.classList.remove("is-unsaved"); unsaved.delete(id); continue; }
        let response;
        sending = id;
        try {
          response = await fetch(`/order/${wanted ? "add" : "remove"}/${id}`, {
            method: "POST",
            headers: { "HX-Request": "true", "HX-Target": `roster-${id}` },
          });
        } catch { response = null; }
        sending = null;
        if (!response || response.status >= 500) { failed = true; break; }
        delay = 0;
        const html = await response.text();
        if (unsaved.get(id) === wanted) unsaved.delete(id);
        if (response.ok) window.htmx.swap(`#roster-${id}`, html, { swapStyle: "outerHTML" });
        mark();
      }
    } finally {
      flushing = false;
    }
    if (unsaved.size && Date.now() - since > GIVE_UP_MS) giveUp();
    note();
    schedule(failed);
  };

  document.addEventListener("htmx:afterSettle", () => { if (unsaved.size) mark(); });
  window.addEventListener("online", () => { if (unsaved.size) { delay = 0; clearTimeout(timer); flush(); } });

  document.addEventListener("htmx:beforeRequest", (e) => {
    const roster = rosterButton(e.target);
    const order = orderButton(e.target);
    if (!roster && !order) return;
    document.documentElement.classList.remove("save-failed");
    if (roster) {
      const li = roster.closest("li");
      show(li, !wantedIn(li));
      if (unsaved.size) { e.preventDefault(); track(idOf(roster)); return; }
      li.classList.add("is-pending");
      return;
    }
    const id = idOf(order);
    if (unsaved.size && rosterRow(id)) { e.preventDefault(); show(rosterRow(id), false); track(id); return; }
    order.closest("li").classList.add("is-leaving");
  });

  document.addEventListener("htmx:afterRequest", (e) => {
    if (e.detail.successful) return;
    const roster = rosterButton(e.target);
    const order = orderButton(e.target);
    if (!roster && !order) return;
    const status = e.detail.xhr?.status ?? 0;
    const unreachable = status === 0 || status >= 500;
    const id = idOf(roster || order);
    if (unreachable && rosterRow(id)) {
      if (order) show(rosterRow(id), false);
      track(id);
      return;
    }
    if (roster) {
      const li = roster.closest("li");
      show(li, savedIn(li));
      li.classList.remove("is-pending");
      return;
    }
    order.closest("li").classList.remove("is-leaving");
  });
})();

/* A tap anywhere on a roster row works its Add or Remove button. */
document.addEventListener("click", (e) => {
  const li = e.target.closest?.(".roster-list li");
  if (!li || li.classList.contains("roster-expand") || e.target.closest("button, a, input")) return;
  li.querySelector("button[hx-post]")?.click();
});

/* Keep a tapped roster row exactly where it was on screen: Safari has no
   scroll anchoring, so the roster would jump under the finger as the order
   list above it grows or shrinks. */
(() => {
  let anchor = null;
  document.addEventListener("htmx:beforeRequest", (e) => {
    const li = e.target.closest?.(".roster-list li[id]");
    anchor = li ? { id: li.id, top: li.getBoundingClientRect().top } : null;
  });
  document.addEventListener("htmx:afterSettle", () => {
    if (!anchor) return;
    const li = document.getElementById(anchor.id);
    if (li) {
      const shift = li.getBoundingClientRect().top - anchor.top;
      if (Math.abs(shift) > 1) window.scrollBy({ top: shift, behavior: "instant" });
    }
    anchor = null;
  });
})();

/* The site header's height, for the other sticky parts to sit beneath it,
   while the header is sticky (a wide screen); 0 otherwise. */
document.addEventListener("DOMContentLoaded", () => {
  const header = document.querySelector("header.brand");
  if (!header) return;
  const wide = window.matchMedia("(min-width: 1000px)");
  const measure = () => {
    const h = wide.matches ? header.getBoundingClientRect().height : 0;
    document.documentElement.style.setProperty("--brand-h", `${Math.ceil(h)}px`);
  };
  measure();
  wide.addEventListener("change", measure);
  if ("ResizeObserver" in window) new ResizeObserver(measure).observe(header);
});

/* Two columns of different lengths on a wide screen (the order pages): the
   longer column scrolls with the page, and the shorter one scrolls with it
   until an end comes into view, then holds there, by position: sticky.
   This script only acts when the scroll direction changes: it places the
   column where it is now, so that nothing moves, and sets the sticky edge
   for the new direction. */
document.addEventListener("DOMContentLoaded", () => {
  const wide = window.matchMedia("(min-width: 1000px)");
  const GAP = 16;
  let lastY = window.scrollY;
  let held = null;
  let mode = "top";
  let frame = 0;
  let lastOffset = null;

  const columns = () => {
    const layout = document.querySelector(".dash-layout");
    const left = layout && layout.querySelector(":scope > .dash-left");
    const right = layout && layout.querySelector(":scope > .order-side");
    return left && right ? { layout, left, right } : null;
  };
  const tall = (el) => el.getBoundingClientRect().height;
  const reset = (el) => {
    el.style.top = el.style.bottom = el.style.marginTop = el.style.marginBottom = el.style.alignSelf = "";
  };
  const topEdge = () => {
    const brand = document.querySelector("header.brand");
    if (!brand) return GAP;
    return brand.getBoundingClientRect().bottom + parseFloat(getComputedStyle(brand).marginBottom);
  };
  const offsetOf = (el) => el.getBoundingClientRect().top - el.parentElement.getBoundingClientRect().top;

  const hold = (el, longHeight, nextMode, from) => {
    const view = window.innerHeight;
    const top = topEdge();
    const height = el.getBoundingClientRect().height;
    const room = Math.max(0, longHeight - height);
    const offset = Math.min(Math.max(0, from ?? offsetOf(el)), room);
    reset(el);
    if (height <= view - top - GAP) {
      el.style.top = `${top}px`;
    } else if (nextMode === "bottom") {
      el.style.marginTop = `${offset}px`;
      el.style.top = `${view - GAP - height}px`;
    } else {
      el.style.alignSelf = "end";
      el.style.marginBottom = `${room - offset}px`;
      el.style.bottom = `${view - height - top}px`;
    }
    mode = nextMode;
  };

  const update = (force) => {
    frame = 0;
    const cols = columns();
    const y = window.scrollY;
    const down = y > lastY;
    const turned = y !== lastY && down !== (mode === "bottom");
    lastY = y;
    if (!cols) return;
    if (!wide.matches) {
      reset(cols.left);
      reset(cols.right);
      held = null;
      lastOffset = null;
      return;
    }
    const short = tall(cols.left) <= tall(cols.right) ? cols.left : cols.right;
    const long = short === cols.left ? cols.right : cols.left;
    if (held !== short) {
      reset(long);
      reset(short);
      held = short;
      lastOffset = null;
      force = true;
    }
    if (y <= 0) {
      reset(short);
      hold(short, tall(long), "bottom", 0);
    } else if (turned) hold(short, tall(long), down ? "bottom" : "top", lastOffset ?? undefined);
    else if (force) hold(short, tall(long), mode);
    lastOffset = offsetOf(short);
  };
  const schedule = () => {
    if (!frame) frame = requestAnimationFrame(() => update(false));
  };
  const refresh = () => requestAnimationFrame(() => update(true));

  window.addEventListener("scroll", schedule, { passive: true });
  window.addEventListener("resize", refresh);
  wide.addEventListener("change", refresh);
  if ("ResizeObserver" in window) {
    const watcher = new ResizeObserver(refresh);
    const watch = () => {
      watcher.disconnect();
      held = null;
      const cols = columns();
      if (cols) [cols.left, cols.right].forEach((el) => watcher.observe(el));
      refresh();
    };
    document.addEventListener("htmx:afterSettle", watch);
    watch();
  }
  refresh();
});

/* The buyer's shared order: telling the buyer when colleagues add drinks by
   code. The sharing panel carries the drinks added by code (data-joins) and
   comes back with every change the poll finds, so each new panel is
   compared with the drinks this tab has already seen. While the buyer is
   looking elsewhere, new drinks are counted in the tab title and, with the
   browser's permission, shown as a notification. */
(() => {
  const seen = new Map();
  let unseen = 0;
  let baseTitle = null;

  const away = () => document.visibilityState !== "visible" || !document.hasFocus();
  const showTitle = () => {
    if (baseTitle === null) baseTitle = document.title.replace(/^\(\d+\) /, "");
    document.title = unseen ? `(${unseen}) ${baseTitle}` : baseTitle;
  };
  const back = () => {
    if (!unseen || away()) return;
    unseen = 0;
    showTitle();
  };
  document.addEventListener("visibilitychange", back);
  window.addEventListener("focus", back);

  const capitalise = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);
  const icon = () => document.querySelector('link[rel="apple-touch-icon"]')?.href;

  const notify = (added) => {
    if (!("Notification" in window) || Notification.permission !== "granted") return;
    const [title, body] = added.length === 1
      ? [`${added[0].name} has added a drink`, capitalise(added[0].drink)]
      : [`${added.length} colleagues have added drinks`, undefined];
    const options = { body, tag: "caffeine-joins", icon: icon() };
    if (navigator.serviceWorker) {
      navigator.serviceWorker.getRegistration("/").then((reg) => {
        if (reg) return reg.showNotification(title, options);
        new Notification(title, options);
      }).catch(() => {});
    } else {
      try { new Notification(title, options); } catch (_) { /* the title still shows the count */ }
    }
  };

  const check = () => {
    const panel = document.querySelector("#share-panel[data-joins]");
    if (!panel) return;
    const joins = dataJSON(panel, "joins", null);
    if (!joins) return;
    const key = panel.dataset.order || "";
    const ids = new Set(joins.map((j) => j.id));
    const before = seen.get(key);
    seen.set(key, ids);
    if (!before) return;
    const added = joins.filter((j) => !before.has(j.id));
    if (!added.length || !away()) return;
    unseen += added.length;
    showTitle();
    notify(added);
  };
  document.addEventListener("htmx:afterSettle", check);
  document.addEventListener("DOMContentLoaded", check);
})();

/* The dashboard's way-finding. On a phone or tablet, the section bar marks
   the section in view and carries the order's drink count and a dot while
   the shared order is taking drinks. On a wide screen, the panel last
   clicked or typed in wears a ring. */
(() => {
  const bar = () => document.querySelector(".dash-sections");

  const mark = (id) => {
    for (const a of bar()?.querySelectorAll("a") ?? []) {
      const on = a.hash === "#" + id;
      a.classList.toggle("is-current", on);
      if (on) a.setAttribute("aria-current", "location");
      else a.removeAttribute("aria-current");
    }
  };

  const facts = () => {
    const nav = bar();
    if (!nav) return;
    const list = document.getElementById("order-list");
    const count = nav.querySelector("[data-drink-count]");
    if (list && count) {
      const n = Number(list.dataset.drinks || 0);
      count.textContent = n;
      count.hidden = !n;
    }
    const panel = document.getElementById("share-panel");
    const live = nav.querySelector(".dash-live");
    if (live) {
      live.hidden = !(panel && panel.classList.contains("share-panel")
        && !panel.matches(".is-closed, .is-placed, .is-complete"));
    }
  };

  let pinned = false;
  const current = () => {
    const nav = bar();
    if (!nav || pinned || getComputedStyle(nav).display === "none") return;
    const ids = [...nav.querySelectorAll("a")].map((a) => a.hash.slice(1));
    const line = nav.getBoundingClientRect().bottom + 80;
    const atEnd = window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 4;
    let id = ids[0];
    for (const candidate of ids) {
      const el = document.getElementById(candidate);
      if (el && el.getBoundingClientRect().top <= line) id = candidate;
    }
    if (atEnd) id = ids[ids.length - 1];
    mark(id);
  };
  let ticking = false;
  window.addEventListener("scroll", () => {
    if (ticking) return;
    ticking = true;
    requestAnimationFrame(() => { ticking = false; current(); });
  }, { passive: true });
  document.addEventListener("click", (event) => {
    const a = event.target.closest?.(".dash-sections a");
    if (!a) { pinned = false; return; }
    mark(a.hash.slice(1));
    pinned = true;
  });
  for (const type of ["wheel", "touchstart", "keydown"]) {
    window.addEventListener(type, () => { pinned = false; }, { passive: true });
  }

  const PANELS = "#dash-you, #order-list, #till-summary, #share-panel, #advance-orders, #roster-picker";
  let active = null;
  const ring = () => {
    document.querySelectorAll(".dash-layout .is-active").forEach((el) => el.classList.remove("is-active"));
    const el = active && document.getElementById(active);
    if (el && el.tagName === "ARTICLE") el.classList.add("is-active");
  };
  const choose = (event) => {
    const panel = event.target.closest?.(PANELS);
    if (!panel || !panel.closest(".dash-layout")) return;
    active = panel.id;
    ring();
  };
  document.addEventListener("pointerdown", choose);
  document.addEventListener("focusin", choose);

  const refresh = () => { current(); facts(); ring(); };
  document.addEventListener("htmx:afterSettle", refresh);
  document.addEventListener("DOMContentLoaded", refresh);
})();

/* An advance order's page: the slim strip takes the band's place at the top
   once the band has scrolled out of view, and both carry the panel's
   closing time as it changes. */
document.addEventListener("DOMContentLoaded", () => {
  const band = document.getElementById("advance-band");
  if (!band) return;
  if ("IntersectionObserver" in window) {
    new IntersectionObserver(([entry]) => {
      document.documentElement.classList.toggle("band-gone", !entry.isIntersecting);
    }).observe(band);
  }
  const closes = () => {
    const text = document.getElementById("share-panel")?.dataset.closes;
    if (!text) return;
    document.querySelectorAll("[data-advance-closes]").forEach((el) => { el.textContent = text; });
  };
  document.addEventListener("htmx:afterSettle", closes);
});
