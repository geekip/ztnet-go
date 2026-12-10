import { Children, isValidElement, useEffect, type ReactNode } from "react";
export default function Head({ children }: { children: ReactNode }) {
  useEffect(() => {
    const owned: HTMLElement[] = [];
    Children.forEach(children, (child) => {
      if (!isValidElement<{ children?: ReactNode; name?: string; content?: string; property?: string }>(child)) return;
      if (child.type === "title") document.title = String(child.props.children ?? "ZTNET-Go");
      else if (child.type === "meta") {
        const el = document.createElement("meta");
        for (const key of ["name", "content", "property"] as const) if (child.props[key]) el.setAttribute(key, child.props[key]);
        document.head.append(el); owned.push(el);
      }
    });
    return () => owned.forEach((el) => el.remove());
  }, [children]);
  return null;
}
