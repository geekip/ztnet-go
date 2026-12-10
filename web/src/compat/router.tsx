import { useMemo, useSyncExternalStore } from "react";
import { supportedLocales } from "~/locales/lang";

type Query = Record<string, string | string[] | undefined>;
export type RouteUrl = string | { pathname?: string; query?: Query; hash?: string };
export interface RouteOptions { locale?: string | false; shallow?: boolean; scroll?: boolean }
type RouteListener = (url: string, options?: { shallow: boolean }) => void;
const listeners = new Set<() => void>();
const routeListeners = new Map<string, Set<RouteListener>>();
const events = {
  on(name: string, listener: RouteListener) {
    if (!routeListeners.has(name)) routeListeners.set(name, new Set());
    routeListeners.get(name).add(listener);
  },
  off(name: string, listener: RouteListener) { routeListeners.get(name)?.delete(listener); },
  emit(name: string, url = "", options = { shallow: false }) {
    routeListeners.get(name)?.forEach((listener) => listener(url, options));
  },
};
function changed() { listeners.forEach((fn) => fn()); }
if (typeof window !== "undefined") {
  window.addEventListener("popstate", changed);
  window.addEventListener("hashchange", changed);
}
const subscribe = (listener: () => void) => { listeners.add(listener); return () => listeners.delete(listener); };
const snapshot = () => window.location.pathname + window.location.search + window.location.hash;

export function readRoute(location = snapshot()) {
  const url = new URL(location, window.location.origin);
  const parts = url.pathname.split("/").filter(Boolean);
  const locale = supportedLocales.includes(parts[0]) ? parts.shift() : "en";
  const path = "/" + parts.join("/");
  const query: Query = {};
  url.searchParams.forEach((value, key) => {
    const existing = query[key];
    query[key] = existing === undefined ? value : [...(Array.isArray(existing) ? existing : [existing]), value];
  });
  let pathname = path;
  if ((parts[0] === "network" || parts[0] === "central") && parts.length === 2) {
    query.id = parts[1]; pathname = `/${parts[0]}/[id]`;
  } else if (parts[0] === "organization" && parts[1]) {
    query.orgid = parts[1];
    pathname = "/organization/[orgid]";
    if (parts[2] === "admin") pathname += "/admin" + (parts[3] ? `/${parts[3]}` : "");
    else if (parts[2]) { query.id = parts[2]; pathname += "/[id]"; }
  }
  return { pathname, path, query, locale, asPath: path + url.search + url.hash };
}

export function resolveHref(href: RouteUrl, locale?: string | false) {
  const current = readRoute();
  let path: string;
  if (typeof href === "string") path = href;
  else {
    path = href.pathname || current.path;
    const search = new URLSearchParams();
    for (const [key, val] of Object.entries(href.query || {})) {
      const placeholder = `[${key}]`;
      if (path.includes(placeholder) && val !== undefined) path = path.replace(placeholder, encodeURIComponent(String(val)));
      else if (Array.isArray(val)) val.forEach((entry) => search.append(key, entry));
      else if (val !== undefined) search.set(key, val);
    }
    if (search.size) path += `?${search}`;
    if (href.hash) path += href.hash.startsWith("#") ? href.hash : `#${href.hash}`;
  }
  const target = new URL(path, window.location.href);
  if (target.origin !== window.location.origin || !/^https?:$/.test(target.protocol)) return target.href;
  if (target.pathname.startsWith("/api/")) return target.pathname + target.search + target.hash;
  const first = target.pathname.split("/")[1];
  if (supportedLocales.includes(first)) return target.pathname + target.search + target.hash;
  const language = locale === false ? "en" : locale || current.locale;
  return (language !== "en" ? `/${language}` : "") + target.pathname + target.search + target.hash;
}

async function navigate(href: RouteUrl, as: RouteUrl | undefined, options: RouteOptions | undefined, replace: boolean) {
  const target = resolveHref(as || href, options?.locale);
  const parsed = new URL(target, window.location.origin);
  if (parsed.origin !== window.location.origin || parsed.pathname.startsWith("/api/")) {
    window.location.assign(parsed.href); return true;
  }
  try { events.emit("routeChangeStart", target, { shallow: !!options?.shallow }); }
  catch { return false; }
  window.history[replace ? "replaceState" : "pushState"]({}, "", target);
  changed();
  events.emit("routeChangeComplete", target, { shallow: !!options?.shallow });
  if (options?.scroll !== false && !options?.shallow) window.scrollTo({ top: 0 });
  return true;
}
const push = (href: RouteUrl, as?: RouteUrl, options?: RouteOptions) => navigate(href, as, options, false);
const replace = (href: RouteUrl, as?: RouteUrl, options?: RouteOptions) => navigate(href, as, options, true);
export function useRouter() {
  const location = useSyncExternalStore(subscribe, snapshot);
  return useMemo(() => ({ ...readRoute(location), push, replace, events, isReady: true,
    locales: supportedLocales, defaultLocale: "en", back: () => window.history.back(), reload: () => window.location.reload(),
    prefetch: async () => undefined }), [location]);
}
