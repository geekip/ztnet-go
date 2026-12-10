import { useState, useEffect, type ComponentType, type ReactElement, type ReactNode } from "react";
import { ThemeProvider } from "next-themes";
import { NextIntlClientProvider } from "next-intl";
import { Toaster } from "react-hot-toast";
import { useRouter } from "next/router";
import { useHandleResize } from "~/hooks/useHandleResize";
import useDynamicViewportHeight from "~/hooks/useDynamicViewportHeight";
import { useFontSizeStore } from "~/utils/store";
import { supportedLocales } from "~/locales/lang";
import english from "~/locales/en/common.json";
import type { AbstractIntlMessages } from "use-intl";
import "~/styles/globals.css";

export type NextPageWithLayout<P = object> = ComponentType<P> & { getLayout?: (page: ReactElement) => ReactNode };
const languages = import.meta.glob<{ default: AbstractIntlMessages }>("../locales/*/common.json");
const fontSizeOptions: Record<string, string> = { Small: "text-[0.75rem]", Medium: "text-[1rem]", Large: "text-[1.25rem]", "Extra Large": "text-[1.5rem]" };

export default function App({ children }: { children: ReactNode }) {
  const { asPath, locale, replace } = useRouter();
  const { fontSize } = useFontSizeStore();
  const [messages, setMessages] = useState<AbstractIntlMessages>(english);
  useHandleResize();
  useDynamicViewportHeight([fontSize]);
  useEffect(() => { document.documentElement.className = fontSizeOptions[fontSize] || "text-[1rem]"; }, [fontSize]);
  useEffect(() => {
    let cancelled = false;
    const load = languages[`../locales/${locale}/common.json`];
    if (load) void load().then((module) => { if (!cancelled) setMessages(module.default); });
    document.documentElement.lang = locale;
    return () => { cancelled = true; };
  }, [locale]);
  useEffect(() => {
    const stored = localStorage.getItem("ztnet-language");
    if (stored && stored !== locale && supportedLocales.includes(stored)) void replace(asPath, asPath, { locale: stored });
  }, [asPath, locale, replace]);
  useEffect(() => {
    const update = () => document.documentElement.style.setProperty("--vh", `${window.innerHeight * 0.01}px`);
    update(); window.addEventListener("resize", update);
    if ("serviceWorker" in navigator) void navigator.serviceWorker.register("/service-worker.js").catch(() => undefined);
    return () => window.removeEventListener("resize", update);
  }, []);
  return <main className="font-sans">
    <ThemeProvider defaultTheme="system" attribute="data-theme" themes={["light", "dark", "black", "business", "forest", "sunset", "luxury", "night", "dim", "cyberpunk"]}>
      <NextIntlClientProvider locale={locale} messages={messages} onError={() => undefined}>
        <Toaster position="bottom-right" toastOptions={{ style: { border: "1px solid #191919", color: "#fff", background: "#404040", wordWrap: "break-word", overflowWrap: "anywhere" } }} />
        {children}
      </NextIntlClientProvider>
    </ThemeProvider>
  </main>;
}
