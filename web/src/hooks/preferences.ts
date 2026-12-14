import { useState, useEffect } from "react";
import type { Theme, View } from "../types/workspace";

function usePreference<T extends string>(key: string, values: T[]) {
  const [value, setValue] = useState<T>(() => {
    const saved = localStorage.getItem("stackpilot." + key) as T;
    return values.includes(saved) ? saved : values[0];
  });
  useEffect(() => {
    localStorage.setItem("stackpilot." + key, value);
  }, [key, value]);
  return [value, setValue] as const;
}

export function usePreferences() {
  const [theme, setTheme] = usePreference<Theme>("theme", [
    "dark",
    "light",
    "system",
  ]);
  const [view, setView] = usePreference<View>("view", ["grid", "list"]);
  const [sidebar, setSidebar] = usePreference("sidebar", [
    "expanded",
    "collapsed",
  ]);
  useEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () => {
      document.documentElement.dataset.theme =
        theme === "system" ? (media.matches ? "dark" : "light") : theme;
    };
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, [theme]);
  return { theme, setTheme, view, setView, sidebar, setSidebar };
}
export type Preferences = ReturnType<typeof usePreferences>;
