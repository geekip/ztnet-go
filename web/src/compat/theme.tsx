import { createContext, useContext, useEffect, useMemo, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
interface ThemeContextValue { theme: string; resolvedTheme: string; systemTheme: string; themes: string[]; setTheme: Dispatch<SetStateAction<string>> }
const ThemeContext = createContext<ThemeContextValue>({ theme: "system", resolvedTheme: "light", systemTheme: "light", themes: [], setTheme: () => undefined });
const system = () => window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
/** Framework-independent equivalent of the upstream theme hook, without injected scripts. */
export function ThemeProvider({ children, defaultTheme = "system", themes = ["light", "dark"], attribute = "data-theme" }: { children: ReactNode; defaultTheme?: string; themes?: string[]; attribute?: string }) {
  const [theme, setTheme] = useState(() => localStorage.getItem("theme") || defaultTheme);
  const [systemTheme, setSystemTheme] = useState(system);
  const resolvedTheme = theme === "system" ? systemTheme : theme;
  useEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const update = () => setSystemTheme(system());
    media.addEventListener("change", update);
    const storage = (event: StorageEvent) => { if (event.key === "theme") setTheme(event.newValue || defaultTheme); };
    window.addEventListener("storage", storage);
    return () => { media.removeEventListener("change", update); window.removeEventListener("storage", storage); };
  }, [defaultTheme]);
  useEffect(() => {
    localStorage.setItem("theme", theme);
    document.documentElement.setAttribute(attribute, resolvedTheme);
    document.documentElement.style.colorScheme = resolvedTheme === "light" ? "light" : "dark";
  }, [theme, resolvedTheme, attribute]);
  const value = useMemo(() => ({ theme, resolvedTheme, systemTheme, themes, setTheme }), [theme, resolvedTheme, systemTheme, themes]);
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}
export const useTheme = () => useContext(ThemeContext);
