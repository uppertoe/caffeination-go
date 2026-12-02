// Caffeine's behaviour: Alpine components and directives, and the page-wide
// listeners. The page's Content Security Policy runs no inline script, so
// every behaviour lives here (or in another file under static/js/), and
// templates name a component (x-data="name") rather than writing code.
// Each area of the app adds its components inside the alpine:init listener.

// The header's theme button: cycleTheme() is defined by the theme resolver
// in layout.html, which runs before first paint.
document.addEventListener("click", (e) => {
  if (e.target.closest("[data-theme-toggle]") && window.cycleTheme) window.cycleTheme();
});

document.addEventListener("alpine:init", () => {});
