// The statistics page: its Alpine components, the geometry the templates
// carry in data- attributes, the shared tooltip, the contents bar and the
// sections' entrance. Loaded by the stats page only, after app.js and
// before Alpine, so the components register on alpine:init.

// Sections are hidden for their entrance animation only once this has run,
// so the page reads in full without JavaScript.
document.documentElement.classList.add("motion");

/* Geometry. The page's Content Security Policy refuses style attributes,
   so values the Python templates wrote inline travel in data- attributes
   and are set here, through the CSSOM, which the policy allows:
   data-left, data-top and data-width are percentages, and data-i, data-s
   and data-w set the custom properties --i, --s and --w. Applied on load
   and to whatever htmx swaps in. */
(() => {
  const percent = { left: "left", top: "top", width: "width" };
  const custom = { i: "--i", s: "--s", w: "--w" };
  const place = (root) => {
    const sel = "[data-left],[data-top],[data-width],[data-i],[data-s],[data-w]";
    const els = [...(root.matches?.(sel) ? [root] : []), ...root.querySelectorAll(sel)];
    for (const el of els) {
      for (const [key, prop] of Object.entries(percent)) {
        if (el.dataset[key] !== undefined) el.style.setProperty(prop, el.dataset[key] + "%");
      }
      for (const [key, prop] of Object.entries(custom)) {
        if (el.dataset[key] === undefined) continue;
        el.style.setProperty(prop, key === "w" ? el.dataset[key] + "%" : el.dataset[key]);
      }
    }
  };
  place(document);
  document.addEventListener("htmx:afterSwap", (e) => place(e.detail.elt?.isConnected ? e.detail.elt : document));
  document.addEventListener("htmx:afterSettle", (e) => place(e.detail.elt?.isConnected ? e.detail.elt : document));
})();

/* Statistics page: one shared tooltip for every chart mark that carries a
   data-tip. Tooltips only repeat what the page already says in text or in
   a "Show the numbers" table, so nothing depends on hovering. Delegated
   from document, so marks swapped in by htmx need no wiring. */
(() => {
  const tip = document.querySelector(".chart-tip");
  if (!tip) return;
  let current = null;

  const place = (x, y) => {
    const pad = 12;
    const { width, height } = tip.getBoundingClientRect();
    let left = x - width / 2;
    left = Math.max(pad, Math.min(left, window.innerWidth - width - pad));
    let top = y - height - 14;
    if (top < pad) top = y + 18;
    tip.style.transform = `translate(${Math.round(left)}px, ${Math.round(top)}px)`;
  };

  const show = (el, x, y) => {
    if (current && current !== el) current.classList.remove("is-hot");
    current = el;
    el.classList.add("is-hot");
    tip.textContent = el.dataset.tip; // labels are data: never innerHTML
    tip.hidden = false;
    place(x, y);
  };

  const hide = () => {
    if (current) current.classList.remove("is-hot");
    current = null;
    tip.hidden = true;
  };

  document.addEventListener("pointermove", (e) => {
    const el = e.target.closest?.("[data-tip]");
    if (el) show(el, e.clientX, e.clientY);
    else if (current) hide();
  });
  document.addEventListener("pointerleave", hide);
  window.addEventListener("scroll", hide, { passive: true });
  document.addEventListener("htmx:beforeSwap", hide);
})();

/* Contents bar: mark the section in view, and keep its chip scrolled into
   sight in the bar. Re-armed after htmx swaps the body. */
(() => {
  let observer = null;
  const arm = () => {
    observer?.disconnect();
    const links = new Map(
      [...document.querySelectorAll(".stats-nav a")]
        .filter((a) => document.getElementById(a.hash.slice(1)))
        .map((a) => [a.hash.slice(1), a])
    );
    if (!links.size) return;
    const visible = new Set();
    observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) e.isIntersecting ? visible.add(e.target.id) : visible.delete(e.target.id);
        const first = [...links.keys()].find((id) => visible.has(id));
        for (const [id, a] of links) {
          const on = id === first;
          a.classList.toggle("is-current", on);
          if (on) a.setAttribute("aria-current", "true");
          else a.removeAttribute("aria-current");
          if (on) {
            // Scroll the bar sideways only, never the page, keeping the chip
            // clear of the part's label pinned at the left. The first chip
            // takes the bar right back to its start.
            const bar = a.parentElement;
            const label = bar.querySelector(".nav-part")?.offsetWidth ?? 0;
            const firstChip = a === bar.querySelector(".nav-chip");
            const left = a.offsetLeft - bar.offsetLeft;
            const target = firstChip ? 0 : left - label - 12;
            if (firstChip ? bar.scrollLeft > 0 : left < bar.scrollLeft + label || left + a.offsetWidth > bar.scrollLeft + bar.clientWidth) {
              bar.scrollTo({ left: target, behavior: "smooth" });
            }
          }
        }
      },
      { rootMargin: "-30% 0px -60% 0px" }
    );
    for (const id of links.keys()) {
      const el = document.getElementById(id);
      if (el) observer.observe(el);
    }
  };
  arm();
  document.addEventListener("htmx:afterSettle", arm);
})();

/* Sections play their entrance once, the first time they come into view,
   and headline numbers count up as they do. Re-armed after htmx swaps. */
(() => {
  const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const countUp = (el) => {
    const text = el.textContent.trim();
    const m = text.match(/^(\d+(?:\.\d+)?)(.*)$/);
    if (still || !m) return;
    const target = parseFloat(m[1]);
    const places = (m[1].split(".")[1] || "").length;
    const start = performance.now();
    const step = (now) => {
      const t = Math.min(1, (now - start) / 900);
      const eased = 1 - Math.pow(1 - t, 3);
      el.textContent = (target * eased).toFixed(places) + m[2];
      if (t < 1) requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  };
  let observer = null;
  const arm = () => {
    observer?.disconnect();
    observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (!e.isIntersecting) continue;
          e.target.classList.add("in-view");
          e.target.querySelectorAll(".headline .num").forEach(countUp);
          observer.unobserve(e.target);
        }
      },
      { threshold: 0.12 }
    );
    document.querySelectorAll(".story:not(.in-view)").forEach((s) => observer.observe(s));
  };
  arm();
  document.addEventListener("htmx:afterSettle", (e) => {
    // A swapped-in fragment inside a section that has already played shows at once.
    e.target.closest?.(".story")?.classList.add("in-view");
    arm();
  });
})();

document.addEventListener("alpine:init", () => {
  /* The drink controls of "How unusual a drink is". The rules of every
     drink and the drink being scored come in data-rules and data-initial;
     the getters say which options the chosen drink takes. */
  Alpine.data("statsDrinkForm", () => ({
    rules: {},
    baseId: "",
    temp: "hot",
    size: "small",
    milk: "full_cream",
    strength: "regular",
    sweetener: "none",
    length: "short",
    init() {
      this.rules = JSON.parse(this.$el.dataset.rules || "{}");
      Object.assign(this, JSON.parse(this.$el.dataset.initial || "{}"));
      this.$watch("baseId", () => this.onBaseChange());
    },
    get rule() {
      return this.rules[this.baseId] || {};
    },
    get isNamed() { return !!this.rule.named; },
    get notNamed() { return !this.rule.named; },
    get hasShots() { return !!(this.rule.shotChoices && this.rule.shotChoices.length); },
    get hasTemp() { return !!(this.rule.allowsIced || this.rule.allowsExtraHot); },
    get allowsExtraHot() { return !!this.rule.allowsExtraHot; },
    get allowsIced() { return !!this.rule.allowsIced; },
    get isSized() { return !!this.rule.sized; },
    get needsMilk() { return this.rule.milkPolicy === "required"; },
    get hasLength() { return !!this.rule.hasLength; },
    get allowsStrength() { return !!this.rule.allowsStrength; },
    get allowsSweetener() { return !!this.rule.allowsSweetener; },
    onBaseChange() {
      const r = this.rule;
      if (r.sized && r.defaultSize && ["small", "regular", "large"].indexOf(this.size) === -1) {
        this.size = r.defaultSize;
      }
      if ((this.temp === "iced" && !r.allowsIced) || (this.temp === "extra_hot" && !r.allowsExtraHot)) this.temp = "hot";
      if (!r.allowsStrength) this.strength = "regular";
    },
  }));

  /* "Options that go together": one tab and its panels shown at a time.
     Each tab and panel names its pair in data-key. */
  Alpine.data("statsPairs", () => ({
    pair: "",
    init() {
      this.pair = this.$el.dataset.pair || "";
    },
    choose() {
      this.pair = this.$el.dataset.key;
    },
    selected() {
      return this.pair === this.$el.dataset.key ? "true" : "false";
    },
    shown() {
      return this.pair === this.$el.dataset.key;
    },
  }));

  /* A Bayesian reading of the before-and-after-midday difference: a normal
     prior centred on no difference, whose spread the reader sets, combined
     with the rounds' estimate (data-est) and standard error (data-se). */
  Alpine.data("statsBayes", () => ({
    prior: 0.5,
    est: 0,
    se: 1,
    init() {
      this.est = parseFloat(this.$el.dataset.est);
      this.se = parseFloat(this.$el.dataset.se);
    },
    get post() {
      const wp = 1 / (this.prior * this.prior);
      const wd = 1 / (this.se * this.se);
      const sd = Math.sqrt(1 / (wp + wd));
      return { mean: this.est * wd * sd * sd, sd };
    },
    phi(z) {
      const t = 1 / (1 + 0.2316419 * Math.abs(z));
      const d = 0.3989423 * Math.exp(-z * z / 2);
      const p = d * t * (0.3193815 + t * (-0.3565638 + t * (1.781478 + t * (-1.821256 + t * 1.330274))));
      return z > 0 ? 1 - p : p;
    },
    fmt(x) {
      return (x < 0 ? "−" : "+") + Math.abs(x).toFixed(2);
    },
    curve(m, s) {
      const pts = [];
      const peak = 1 / (Math.min(this.post.sd, this.prior) * 2.5066);
      for (let i = 0; i <= 80; i++) {
        const x = -1.5 + 3 * i / 80;
        const y = Math.exp(-0.5 * ((x - m) / s) ** 2) / (s * 2.5066);
        pts.push((i / 80 * 600).toFixed(1) + "," + (98 - Math.min(1, y / peak) * 92).toFixed(1));
      }
      return "M" + pts.join(" L");
    },
    get priorCurve() {
      return this.curve(0, this.prior);
    },
    get postCurve() {
      return this.curve(this.post.mean, this.post.sd);
    },
    get priorLabel() {
      return "How sceptical the prior is: a standard deviation of " + Number(this.prior).toFixed(2) + " shots";
    },
    get result() {
      const p = this.post;
      return "The posterior puts the difference at " + this.fmt(p.mean) + " shots, with a 95% credible interval of " +
        this.fmt(p.mean - 1.96 * p.sd) + " to " + this.fmt(p.mean + 1.96 * p.sd) + ", and gives a " +
        Math.round(this.phi(-p.mean / p.sd) * 100) + "% probability that afternoon drinks are weaker.";
    },
  }));
});
