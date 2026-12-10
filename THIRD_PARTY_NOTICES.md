# Third-party notices and project provenance

## Project license

This project is distributed under GNU GPL version 3. See [LICENSE](LICENSE).

The initial implementation is original Go and React code. Its product direction is inspired by [ZTNET](https://github.com/sinamics/ztnet), a GPL-3.0 project by sinamics and contributors. The initial release does not copy ZTNET source files, React components, branding or its rule compiler. It is not a complete port of ZTNET and is not an official ZeroTier product.

If later versions import upstream files, their original notices, applicable licenses and source revision must be recorded here and preserved in those files.

## Runtime dependencies

Go module versions are pinned in `go.mod` and `go.sum`; browser dependency versions are pinned in `web/package-lock.json`.

The release packaging script copies the license, copyright, patent and notice files from the exact Go runtime modules and npm production dependencies used in the build into `licenses/`. `licenses/manifest.json` identifies the components and versions. These notices accompany both architecture packages. The Go standard library's notices are included as well.

Principal components include:

| Component | Purpose | License source |
|---|---|---|
| Go standard library | HTTP, embedded assets, process and cryptographic primitives | https://go.dev/LICENSE |
| modernc.org/sqlite and its dependencies | SQLite without CGO | https://pkg.go.dev/modernc.org/sqlite |
| React and React DOM | Browser UI | https://github.com/facebook/react/blob/main/LICENSE |
| golang.org/x/term and dependencies, when linked | Hidden terminal password entry | https://cs.opensource.google/go/x/term |

The included `licenses/` directory is authoritative for the dependency versions in a specific binary. Development tools such as Vite and TypeScript are used to build the frontend and are not server runtime requirements.

## ZeroTier is a separate program

ZeroTier One, its controller, Planet files, private identities and API tokens are not included in these packages. Users supply and operate their own ZeroTier instance.

ZeroTier components have their own licenses. In particular, ZeroTier One 1.16.2 distinguishes its MPL-2.0 agent code from controller components under its Source-Available License. Review the license applicable to the exact ZeroTier version and intended use: https://github.com/zerotier/ZeroTierOne/blob/1.16.2/nonfree/LICENSE.md . This project's GPL does not replace that license.
