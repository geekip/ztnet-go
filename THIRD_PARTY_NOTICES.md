# Third-party notices and provenance

## Project and reused ZTNET source

ZTNET Go is distributed under GNU GPL version 3. See [LICENSE](LICENSE).

Starting with **v0.2.0-alpha.1**, this repository directly reuses the ZTNET browser application from [sinamics/ztnet](https://github.com/sinamics/ztnet), pinned to commit **ecca2cabed92aa6ef964561c03df7808ab4ec82a**. The upstream GPL-3.0 license is retained at `web/UPSTREAM-LICENSE` and included in release notices. Copyright remains with the upstream authors and contributors.

Reused material includes `web/src/pages`, components, hooks, icons, styles, locales, public images/PWA assets, supporting browser utilities, and the default email template bodies in `internal/compat/assets/mail-defaults.json`. The browser application has been adapted from Next.js to a Vite static SPA. The Go backend implements the upstream contracts with SQLite, cookie sessions and SSE. The original upstream notices in copied files are preserved. Original and adapted source is available in this GitHub repository at each release tag.

The initial v0.1.0-alpha.1 UI was an original implementation; that description applies only to that historical release. This release replaces it with the adapted upstream UI. ZTNET Go is an independent project, not an official ZeroTier or upstream ZTNET distribution. Product names and artwork retain their owners' rights; the source license does not grant trademark rights.

## Embedded JavaScript components

- **ZeroTier Flow Rules compiler**: `internal/compat/flow-rule-compiler.js`, originally Copyright (c)2019 ZeroTier, Inc., imported through the same pinned ZTNET source. Its original header gives a Business Source License change date of **2025-01-01** and **Apache License 2.0** thereafter. The header is retained; the ES module export is adapted for Goja. Applicable Apache text and attribution are in `licenses/flow-compiler/` and release `licenses/zerotier-flow-rule-compiler/`.
- **EJS 5.0.1**: the browser bundle at `internal/compat/assets/ejs.js` is used only to render the original administrator email templates in an isolated Goja runtime. Its **Apache-2.0** license is retained alongside it at `EJS-LICENSE`. No Node.js process or EJS filesystem include API is supplied by this application.
- Planet encoding is an independently written Go implementation of the public wire format described by ZeroTier One's MPL-2.0 `World.hpp`, `Identity.hpp`, `InetAddress.hpp` and `ECC.cpp`. The separate upstream `ztmkworld` / `ztnodeid` AGPL implementation and executables are **not copied or bundled**. The interoperability test vector was generated with official ZeroTier One 1.16.2 in an isolated temporary environment; its included signing key is a public test fixture, never an operational key.

## Dependency notices

Exact Go module versions are pinned in `go.mod` and `go.sum`; browser dependencies are pinned in `web/package-lock.json`. Packaging collects license, copyright, patent and notice files from linked Go modules, the Go standard library, npm production dependencies, and the Tailwind/DaisyUI packages whose CSS is shipped. `licenses/manifest.json` in each release identifies the components and versions.

Principal components include Go, modernc.org/sqlite, React/React DOM, tRPC, TanStack Query/Table, CodeMirror, Tailwind, DaisyUI, Goja, EJS, coreos/go-oidc, go-jose, go-qrcode, and the linked golang.org/x modules. Their individual licenses remain applicable. Build tools do not become server runtime requirements.

## Separate ZeroTier service

ZeroTier One, its controller implementation, operational identities and API tokens are not included in these packages. Operators supply and run their own ZeroTier service.

ZeroTier components carry their own licenses. For example, ZeroTier One 1.16.2 distinguishes MPL-2.0 agent source from controller components under its Source-Available License. Review the terms for the exact version and intended use: <https://github.com/zerotier/ZeroTierOne/blob/1.16.2/nonfree/LICENSE.md>. This project's GPL does not replace those terms.
