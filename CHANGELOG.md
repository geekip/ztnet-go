# Changelog

## v0.2.0-alpha.2

Fix login and other browser writes behind HTTPS reverse proxies that rewrite Host.

- Use the configured `http.public_url` as the browser origin. Match scheme, hostname and effective port, including default HTTP and HTTPS ports.
- Keep the Host-based fallback for configurations without a public URL. Keep cross-site, CSRF, and secure cookie protections in place.
- Add proxy login and logout regression coverage and a diagnostic that does not attempt authentication.
- No database or ZeroTier changes. When upgrading, set `http.public_url` to the actual browser origin, including any non-default port.

## v0.2.0-alpha.1

Reuse the original ZTNET browser application and implement its contracts in Go with SQLite.

- Pin upstream source to ecca2cabed92aa6ef964561c03df7808ab4ec82a; preserve 35 pages, 117 components, 11 locales, styles and original interactions.
- Replace Next.js server runtime, Prisma/PostgreSQL, Better Auth and Socket.IO with static route/auth adapters, Go handlers, SQLite and authenticated SSE.
- Implement all 135 procedures used by the imported browser, plus original REST token routes and supporting server procedures.
- Add multi-user accounts, groups, expiration, quotas, organizations, invitations, chat, notes and permission checks.
- Add TOTP and recovery codes, device/session revocation, password reset/email verification and OAuth/OIDC with PKCE, nonce and browser-bound state.
- Add member stash/permanent deletion/recovery, filtering/pagination, route/IP/DNS settings, Flow Rules compilation, Central and member status history.
- Add encrypted configuration, hot-swappable controller connection, mail templates and organization notifications, HTTPS webhooks and audit retention.
- Add native Planet encoding/signing, download and configuration import/export, with original files preserved for reset.
- Add SQLite/ZeroTier backup archives, version checks, restore preflight, recovery snapshots and cross-installation secret re-encryption.
- Migrate schema 1 to 2, retain existing administrator accounts and expose unassigned controller networks for explicit ownership assignment.
- Preserve CGO-free amd64/arm64 binaries and native Alpine/OpenRC deployment.

### Verification and operational scope

- Tests exercise real SQLite, permission boundaries, invitations, MFA, simulated signed OIDC, REST scopes, controller updates, flow rules, member lifecycle, status sampling, SMTP templates, webhooks, backups and original UI interactions.
- Planet output matches a signed reference produced by official ZeroTier One 1.16.2 byte for byte.
- External SMTP/OIDC/Central/Webhook deployments need operator configuration; tests use local or deterministic simulated services where credentials are required.
- Restore of ZeroTier files requires the ZeroTier service to be stopped. A generated/restored Planet takes effect after ZeroTier restarts.
- SQLite restore invalidates active sessions; PostgreSQL dumps are not a supported backup format.
- Webhook delivery is bounded in memory and has no persistent retry queue. Full browser visual acceptance, arm64 runtime and multi-node P2P acceptance are not claimed.

## v0.1.0-alpha.1

Initial Go implementation for a single administrator and an existing ZeroTier controller.

- Embed a React management UI in one Go executable.
- Store administrator accounts, sessions, member metadata and audit events in SQLite.
- Add controller status, network lifecycle, address pools, managed routes and member authorization.
- Support custom controller API URL and token file paths.
- Add explicit administrator creation/password-reset commands, cookie sessions and CSRF checks.
- Build Linux amd64 and arm64 packages without CGO; include configuration and OpenRC deployment examples.
- Add automated checks, Alpine amd64 smoke verification and version-triggered GitHub Releases.

### Scope

- ZeroTier One and Planet are supplied by the operator, not bundled or replaced.
- UI and backend are original implementations inspired by ZTNET; this is not full ZTNET feature parity.
- One controller and administrator-managed networks; no organization tenancy, OAuth, webhook delivery, Planet generation or Flow Rules text compiler in this release.
- Linux arm64 is cross-built; the initial CI runtime check targets Alpine amd64.
