// Pre-render theme bootstrap. It runs before the application bundle and picks
// the same theme the application will use, so the first paint never shows the
// other theme and then switches.
//
// Order: an explicit saved theme, then the deployment default published by the
// backend in the `thingatlas-deployment` cookie. A hosted deployment starts in
// Atlas; every other deployment starts in HomeBox. This mirrors
// `resolveTheme` in `frontend/lib/data/themes.ts`.
try {
  const preferences = JSON.parse(localStorage.getItem("homebox/preferences/location") || "null");
  const savedTheme = preferences && typeof preferences.theme === "string" ? preferences.theme : null;

  const deployment = document.cookie
    .split("; ")
    .find(cookie => cookie.startsWith("thingatlas-deployment="))
    ?.slice("thingatlas-deployment=".length);

  const theme = savedTheme || (deployment === "hosted" ? "atlas" : "homebox");

  document.documentElement.setAttribute("data-theme", theme);
  document.documentElement.classList.add("theme-" + theme);
} catch (e) {
  console.error("Failed to set theme", e);
}
