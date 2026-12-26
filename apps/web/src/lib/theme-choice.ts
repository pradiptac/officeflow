import type { Theme } from "./theme";

/** Changes the colours at once, and keeps the choice in this browser for a year: the server puts it into every page, so that nothing flashes. */
export function keepTheme(value: Theme) {
  if (value) {
    document.documentElement.dataset.theme = value;
  } else {
    delete document.documentElement.dataset.theme;
  }
  document.cookie = `theme=${value ?? ""}; path=/; max-age=${value ? 31_536_000 : 0}; samesite=lax`;
}
