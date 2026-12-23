export type Theme = "system" | "light" | "dark";

const storageKey = "localsmtp-theme";

export function savedTheme(): Theme {
  const saved = localStorage.getItem(storageKey);
  return saved === "light" || saved === "dark" ? saved : "system";
}

export function applyTheme(theme: Theme) {
  document.documentElement.style.colorScheme = theme === "system" ? "light dark" : theme;
  localStorage.setItem(storageKey, theme);
}
