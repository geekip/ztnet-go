import { Children, cloneElement, isValidElement, type ComponentProps, type ReactElement } from "react";
import OriginalClipboard from "react-copy-to-clipboard";
type Props = ComponentProps<typeof OriginalClipboard> & { title?: string };
/** Preserve the upstream clipboard behavior while passing the tooltip to its child. */
export function CopyToClipboard({ children, title, ...props }: Props) {
  const child = Children.only(children) as ReactElement<{ title?: string }>;
  return <OriginalClipboard {...props}>{title && isValidElement(child) ? cloneElement(child, { title }) : child}</OriginalClipboard>;
}
export default CopyToClipboard;
