# Changelog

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
