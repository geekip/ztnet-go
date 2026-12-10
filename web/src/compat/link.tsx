import { forwardRef, type AnchorHTMLAttributes, type MouseEvent } from "react";
import { resolveHref, useRouter, type RouteUrl } from "./router";

interface Props extends Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  href: RouteUrl; as?: RouteUrl; locale?: string | false; shallow?: boolean; replace?: boolean;
  scroll?: boolean; prefetch?: boolean; passHref?: boolean; legacyBehavior?: boolean;
}
const Link = forwardRef<HTMLAnchorElement, Props>(function Link(
  { href, as, locale, shallow, replace, scroll, prefetch: _prefetch, passHref: _passHref, legacyBehavior: _legacy, onClick, ...props }, ref,
) {
  const router = useRouter();
  const target = resolveHref(as || href, locale);
  const click = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || props.target === "_blank" || props.download) return;
    const url = new URL(target, window.location.origin);
    if (url.origin !== window.location.origin || url.pathname.startsWith("/api/")) return;
    event.preventDefault();
    void router[replace ? "replace" : "push"](href, as, { locale, shallow, scroll });
  };
  return <a {...props} ref={ref} href={target} onClick={click} />;
});
export default Link;
