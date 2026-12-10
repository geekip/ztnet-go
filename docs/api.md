# HTTP API

ZTNET Go exposes three interfaces with different credentials:

| Interface | Purpose | Authentication |
|---|---|---|
| `/api/trpc/*`, `/api/auth/*`, `/api/bootstrap`, `/api/events` | Original ZTNET browser UI | Browser session; CSRF token on authenticated mutations |
| `/api/v1/*` | ZTNET-compatible automation | Scoped API token |
| `/api/networks*`, `/api/controller/status`, `/api/audit` | Earlier Go alpha integrations | Browser session and **platform ADMIN**; CSRF on mutations |

The ZeroTier controller's `authtoken.secret` is a separate credential. It is read by the server and never returned by these interfaces. The original UI procedure names and historical spellings are retained; the implementation is Go and SQLite.

## Browser authentication

The `ztnet_session` cookie is `HttpOnly`, `SameSite=Strict`, and optionally `Secure` according to `http.secure_cookie`. Sessions expire after 12 hours. Signed-in mutations require `X-CSRF-Token`, obtained at sign-in or from `/api/bootstrap`.

For unsafe methods, a supplied browser `Origin` must match `http.public_url` by scheme, hostname and effective port. When that setting is absent the check uses the request Host and the HTTPS setting inferred from TLS or secure cookies. Proxy headers do not establish trust. Cross-site Fetch Metadata is still rejected. Requests without an Origin, such as API clients, remain subject to their usual authentication and CSRF checks.

| Method and path | Request | Response/behavior |
|---|---|---|
| `GET /api/health` | — | `{status:"ok",version:…}` |
| `GET /api/bootstrap` | — | `{authenticated,user,session,csrfToken?,orgIds,oauthEnabled,oauthExclusiveLogin,enableRegistration}` |
| `GET /api/auth/session` | — | Same bootstrap payload |
| `POST /api/auth/login` or `/api/auth/sign-in/email` | `{username,password,totpCode?,recoveryCode?}`; `email` may replace `username` | Profile, session expiry, CSRF token, cookies |
| `POST /api/auth/logout` or `/api/auth/sign-out` | `{}` | Deletes the current session |
| `POST /api/auth/password` | `{currentPassword,newPassword}` | Changes password and revokes sessions |
| `POST /api/auth/two-factor/totp/setup` | `{password}` | `{secret,dataUri}`; PNG QR code |
| `POST /api/auth/two-factor/totp/enable` | `{totpCode}` | `{success:true,recoveryCodes:[…]}` |
| `POST /api/auth/two-factor/totp/disable` | `{totpCode}` | Disables TOTP and revokes sessions |
| `POST /api/auth/user/invalidateUserDevice` | No fields required | Clears the current device cookie |
| `POST /api/auth/sign-in/social` | `{provider:"oauth",callbackURL?,errorCallbackURL?}` | `{url,redirect:true}` |
| `GET /api/auth/callback/oauth` | Provider supplies `code` and `state` | Verifies OAuth/OIDC; redirects to a same-origin URL |

`session` is `null` or `{user,expires}`. Application user IDs are strings representing SQLite account IDs. `orgIds` is an array of `{id}`. Existing CLI usernames, including `admin`, still work; registered accounts accept normalized email addresses. Passwords contain 12–128 bytes.

TOTP uses six digits, a 30-second step, and a one-step clock tolerance. Accepted codes cannot be replayed. Recovery codes are shown once and individually consumed. `auth.deleteUserDevice` revokes all sessions bound to that recognized browser.

Ordinary auth errors include `error.code`, `error.message`, and `message`. Original TOTP endpoints retain a string `error` field, such as `incorrect-password`, for upstream UI compatibility.

## REST API tokens

Create tokens in the UI account/API-token settings or through `auth.addApiToken`:

```json
{
  "name": "automation",
  "daysToExpire": "30",
  "apiAuthorizationType": ["PERSONAL", "ORGANIZATION"]
}
```

`daysToExpire` accepts positive days as a string, `"never"`, or an empty string. The raw token is returned **only at creation**; SQLite stores its SHA-256 hash. Listing tokens returns metadata, scopes, expiry, and active status. Revocation takes effect immediately. Account status, account/group expiry, and current organization membership are checked when a token is used.

```sh
curl -H "x-ztnet-auth: $ZTNET_API_TOKEN" \
  https://ztnet.example/api/v1/network
```

`Authorization: Bearer $ZTNET_API_TOKEN` is also accepted. If both headers are present, their tokens must agree. Browser cookies do not authorize REST requests, so REST does not require a browser CSRF token.

`PERSONAL` grants access to the owner's personal resources. `ORGANIZATION` permits organization routes subject to membership and role. Neither scope bypasses ownership. `/org/{orgid}/network/{nwid}` must identify a network actually belonging to that organization, and personal routes do not expose organization networks.

### REST routes

Success is HTTP 200 except where noted. Errors use `{error:"message",message:"message",code:"CODE"}`. Network IDs are 16 lowercase hexadecimal characters; member IDs are 10. Organization and user IDs are application IDs, not ZeroTier IDs.

| Method and path | Required scope/role | Behavior |
|---|---|---|
| `GET /api/v1/network` | PERSONAL | Owner's personal networks, details, member counts |
| `POST /api/v1/network` | PERSONAL; personal/group policy | Creates a private network; `{name?}` |
| `GET /api/v1/network/{nwid}` | PERSONAL; owner | Network details/member count |
| `GET /api/v1/network/{nwid}/member` | PERSONAL; owner | Member list |
| `GET /api/v1/network/{nwid}/member/{nodeid}` | PERSONAL; owner | One member |
| `POST` or `PATCH /api/v1/network/{nwid}/member/{nodeid}` | PERSONAL; owner with write access | Updates `name`, `description`, `authorized`, or `deleted:false` |
| `DELETE /api/v1/network/{nwid}/member/{nodeid}` | PERSONAL; owner with write access | Stashes the member |
| `GET /api/v1/org` | ORGANIZATION | Organizations the token owner belongs to |
| `GET /api/v1/org/{orgid}` | ORGANIZATION; READ_ONLY+ | `{id,name,createdAt,ownerId,networks:[{nwid,name}]}` |
| `GET /api/v1/org/{orgid}/user` | ORGANIZATION; READ_ONLY+ | `{orgId,userId,name,email,role}` member rows |
| `GET /api/v1/org/{orgid}/network` | ORGANIZATION; READ_ONLY+ | Organization networks/details/member counts |
| `POST /api/v1/org/{orgid}/network` | ORGANIZATION; USER+ | Creates a network; `{name?}`; quota checked |
| `GET /api/v1/org/{orgid}/network/{nwid}` | ORGANIZATION; READ_ONLY+ | Network details |
| `POST` or `PATCH /api/v1/org/{orgid}/network/{nwid}` | ORGANIZATION; USER+, configuration policy | Updates allowed network fields |
| `DELETE /api/v1/org/{orgid}/network/{nwid}` | ORGANIZATION; USER+ | Deletes network; HTTP 204 |
| `GET /api/v1/org/{orgid}/network/{nwid}/member` | ORGANIZATION; READ_ONLY+ | Member list |
| `GET /api/v1/org/{orgid}/network/{nwid}/member/{nodeid}` | ORGANIZATION; READ_ONLY+ | One member |
| `POST` or `PATCH /api/v1/org/{orgid}/network/{nwid}/member/{nodeid}` | ORGANIZATION; USER+ | Member patch; authorization quota checked |
| `DELETE /api/v1/org/{orgid}/network/{nwid}/member/{nodeid}` | ORGANIZATION; USER+ | Stashes the member |
| `POST /api/v1/user` | PERSONAL and platform ADMIN; first-account exception below | Creates an account |
| `GET /api/v1/stats` | PERSONAL and platform ADMIN | Counts, recent logins, version, uptime, registration/custom-root flags |

The upstream personal network detail route is read-only. Full personal network configuration/deletion remains available through the browser UI/tRPC.

Organization network patch fields are `name`, `description`, `flowRule`, `mtu`, `private`, `dns`, `ipAssignmentPools`, `routes`, `v4AssignMode`, and `v6AssignMode`. `mtu` accepts the upstream string representation. Configuration fields honor `networkConfigRole` (`USER`, `MODERATOR`, `ADMIN`). Flow rules are compiled before controller writes. Unknown fields and invalid addresses are rejected before changing state.

Organization member patch fields are `name`, `description`, `authorized`, `activeBridge`, `capabilities`, `ipAssignments`, `noAutoAssignIps`, `ssoExempt`, `tags`, and `deleted`. Boolean `false` and empty arrays are preserved. `deleted:true` is rejected; use DELETE to stash. Editing a stashed member without `deleted:false` returns HTTP 409. Authorization/restoration cannot exceed an organization member cap.

Example network patch:

```json
{
  "name": "office",
  "mtu": "1400",
  "dns": {"domain": "internal.example", "servers": ["10.42.0.1"]},
  "routes": [{"target": "10.42.0.0/24", "via": null}]
}
```

Example account creation:

```json
{
  "email": "operator@example.com",
  "name": "Operator",
  "password": "replace-with-a-long-unique-password",
  "expiresAt": "2027-12-01T00:00:00Z",
  "generateApiToken": true
}
```

`expiresAt` and `generateApiToken` are optional. Response: `{user,apiToken?}`. A generated token has both scopes and lasts one day. If the database has no users, this route creates the first ADMIN without an API key; that account cannot expire. After any account exists, a PERSONAL administrator token is required. Subsequent REST-created users have USER role and the default group.

## Original UI tRPC

Queries use `GET /api/trpc/{procedure}?input=…`; mutations use POST. Inputs/results retain the upstream JSON envelope:

```json
{"json":{"organizationId":"APPLICATION_ORGANIZATION_ID"}}
```

```json
{"result":{"data":{"json":{"example":"procedure result"}}}}
```

For a batch, join procedure names with commas, add `batch=1`, and send an object indexed by numeric-string keys, each containing its input envelope. Results are an ordered array. Mixed/error batches use HTTP 207 and per-entry error data. Single errors contain `error.json.message` and `error.json.data.{code,httpStatus,path}`.

The canonical organization namespace is **`org`**; `organization` is an alias. Case and historical spellings such as `Anotation` and `Anotations` are preserved. A signed-in procedure may additionally require ownership, an organization role, or the configured network-editing threshold.

Public entry points include registration, password/email/MFA recovery, and invitation prevalidation. They enforce expiry, email binding, registration settings, token consumption, and rate limits. Account creation and invitation consumption share a transaction. Deleting an invitation revokes it. `auth.changePasswordFromJwt` retains its historical name but uses an opaque, hashed, database-backed, single-use reset token.

`auth.validateEmailVerificationToken` and `org.preValidateUserInvite` retain query names even though they consume tokens. Those state-changing sections are serialized. Other authenticated mutations require CSRF.

Organization roles are separate from platform roles and ordered READ_ONLY, USER, MODERATOR, ADMIN. Owners cannot be removed or demoted. Account status/role changes revoke sessions. Administrators cannot delete/demote themselves through these procedures, and ADMIN accounts cannot be disabled or assigned group expiry.

## Live events, mail, and webhooks

`GET /api/events` is a cookie-authenticated Server-Sent Events stream. Optional `networkId` and `organizationId` filters require access to those resources. Authorization is rechecked for delivered events and sessions periodically revalidated. Organization chat uses `organization-message` with `{organizationId,message}`. Chat messages/read markers persist in SQLite; the UI query returns the latest 30 messages.

Organization notification templates use upstream `{{variable}}` syntax. Instance templates retain EJS syntax. SMTP settings and overrides persist in SQLite. Test-send procedures perform delivery and return errors if SMTP is missing or delivery fails. Notification failure after a successful network action is logged without pretending the network action failed.

New organization webhooks are enabled. Delivery uses HTTPS, revalidates/pins resolved addresses, does not follow redirects, and records delivery status. Nonempty webhook secrets produce `X-ZTNET-Signature: sha256=<hex>` over the raw JSON body using HMAC-SHA256. The event list determines which notifications are sent.

## OAuth/OIDC

| Environment variable | Meaning |
|---|---|
| `OAUTH_ID`, `OAUTH_SECRET` | Client ID and secret |
| `OAUTH_WELLKNOWN` | OIDC discovery URL |
| `OAUTH_AUTHORIZATION_URL` | Explicit authorization endpoint/override |
| `OAUTH_ACCESS_TOKEN_URL` | Explicit token endpoint/override |
| `OAUTH_USER_INFO` | User-info endpoint/override |
| `OAUTH_SCOPE` | Space-separated scopes; default `openid profile email` |
| `OAUTH_EXCLUSIVE_LOGIN` | `true` disables password sign-in |
| `OAUTH_ALLOW_NEW_USERS` | `false` prevents OAuth account creation |

Register `{http.public_url}/api/auth/callback/oauth` at the provider. Set `http.public_url` to the external origin, especially behind a reverse proxy. Recovery, email-verification, and organization-invitation mail also require this value so links are absolute. Provider endpoints require HTTPS; loopback HTTP is accepted for development.

OAuth uses browser-bound single-use state and PKCE. OIDC verifies signature, issuer, audience, expiry, nonce, and user-info subject. Existing-account email linking requires a provider-verified email, after which the stable provider subject is persisted. Generic OAuth requires a stable `sub` or `id` and an email. Local TOTP applies to password sign-in as upstream does; OAuth uses the identity provider's authentication policy. Outside exclusive mode, OAuth account creation also respects `enableRegistration`.

## Earlier alpha routes

All authenticated legacy data routes require **platform ADMIN** in the multi-user build. Non-admin integrations should use scoped REST. These old routes operate directly on the controller; they do not replace organization ownership APIs.

| Method/path | Result |
|---|---|
| `GET /api/controller/status` | `{connected:true,controller:…}` |
| `GET /api/networks` | `{networks:[…]}` |
| `POST /api/networks` | Validated creation fields → `{network:…}` |
| `GET /api/networks/{nwid}` | `{network:…}` |
| `PATCH /api/networks/{nwid}` | Validated patch → `{network:…}` |
| `DELETE /api/networks/{nwid}` | `{ok:true}` |
| `GET /api/networks/{nwid}/members` | `{members:[…]}` |
| `PATCH /api/networks/{nwid}/members/{nodeid}` | `{authorized?,ipAssignments?,noAutoAssignIps?,activeBridge?,name?,note?}` → `{member:…}` |
| `DELETE /api/networks/{nwid}/members/{nodeid}` | `{ok:true}` |
| `GET /api/audit?limit=50` | `{events:[…]}` |

## Configuration/storage

See [deploy/config.example.json](../deploy/config.example.json). `http.public_url` is the external origin; `http.secure_cookie` should be true when browsers use HTTPS. Relative paths resolve against the configuration-file directory. `zerotier.home` is the native ZeroTier state directory and defaults to the controller-token file's directory.

SQLite stores accounts, session hashes, metadata, invitations, API-token hashes, messages, settings, and caches. Passwords use PBKDF2-SHA256 with 600,000 iterations. SMTP, Central, TOTP, and OAuth-flow secrets are encrypted using `master.key`; retain that key with database backups.

The Go binary embeds UI assets and uses SQLite. ZeroTier One remains a separate service, with its own controller state/identity. Controller/member status does not guarantee that every pair of remote members has a direct P2P path.

## Procedure inventory

The following index lists registered procedure names. `Q` denotes a query and `M` a mutation. `authenticated` is the initial gate; resource-level checks still apply. The original TypeScript router schemas describe detailed UI input shapes.

| Procedure | Type | Entry access |
|---|---|---|
| `admin.addUserGroup` | M | admin |
| `admin.assignNetworkToUser` | M | admin |
| `admin.assignUserGroup` | M | admin |
| `admin.changeRole` | M | admin |
| `admin.clearMemberStatusLog` | M | admin |
| `admin.createBackup` | M | admin |
| `admin.createUser` | M | admin |
| `admin.deleteBackup` | M | admin |
| `admin.deleteInvitationLink` | M | admin |
| `admin.deleteUser` | M | admin |
| `admin.deleteUserGroup` | M | admin |
| `admin.downloadBackup` | M | admin |
| `admin.generateInviteLink` | M | admin |
| `admin.getActivityLog` | Q | admin |
| `admin.getActivityLogOrganizations` | Q | admin |
| `admin.getAllOptions` | Q | admin |
| `admin.getControllerOptions` | Q | admin |
| `admin.getControllerStats` | Q | admin |
| `admin.getDefaultMailTemplate` | M | admin |
| `admin.getIdentity` | Q | admin |
| `admin.getInvitationLink` | Q | admin |
| `admin.getMailTemplates` | Q | admin |
| `admin.getMemberStatusLog` | Q | admin |
| `admin.getMemberStatusLogNetworks` | Q | admin |
| `admin.getOrganizationQuotas` | Q | admin |
| `admin.getPlanet` | Q | admin |
| `admin.getUser` | Q | admin |
| `admin.getUserGroups` | Q | admin |
| `admin.getUsers` | Q | admin |
| `admin.listBackups` | Q | admin |
| `admin.makeWorld` | M | admin |
| `admin.resetWorld` | M | admin |
| `admin.restoreBackup` | M | admin |
| `admin.sendTestMail` | M | admin |
| `admin.setControllerOptions` | M | admin |
| `admin.setMail` | M | admin |
| `admin.setMailTemplates` | M | admin |
| `admin.unlinkedNetwork` | Q | admin |
| `admin.updateActivityLogSettings` | M | admin |
| `admin.updateGlobalOptions` | M | admin |
| `admin.updateMemberStatusLogSettings` | M | admin |
| `admin.updateOrganizationQuotas` | M | admin |
| `admin.updateUser` | M | admin |
| `admin.uploadBackup` | M | admin |
| `auth.addApiToken` | M | authenticated |
| `auth.changePasswordFromJwt` | M | public |
| `auth.deleteApiToken` | M | authenticated |
| `auth.deleteUserDevice` | M | authenticated |
| `auth.getApiToken` | Q | authenticated |
| `auth.me` | Q | authenticated |
| `auth.passwordResetLink` | M | public |
| `auth.register` | M | public |
| `auth.sendVerificationEmail` | M | authenticated |
| `auth.setZtApi` | M | authenticated |
| `auth.update` | M | authenticated |
| `auth.updateUserOptions` | M | authenticated |
| `auth.validateEmailVerificationToken` | Q | public |
| `auth.validateResetPasswordToken` | Q | public |
| `mfaAuth.mfaResetLink` | M | public |
| `mfaAuth.mfaResetValidation` | M | public |
| `mfaAuth.mfaValidateToken` | Q | public |
| `mfaAuth.validateRecoveryToken` | M | public |
| `network.addAnotation` | M | authenticated |
| `network.advancedIpAssignment` | M | authenticated |
| `network.createNetwork` | M | authenticated |
| `network.deleteNetwork` | M | authenticated |
| `network.dns` | M | authenticated |
| `network.easyIpAssignment` | M | authenticated |
| `network.enableIpv4AutoAssign` | M | authenticated |
| `network.getAnotation` | Q | authenticated |
| `network.getFlowRule` | M | authenticated |
| `network.getMemberStatusEvents` | Q | authenticated |
| `network.getNetworkById` | Q | authenticated |
| `network.getNetworkMembers` | Q | authenticated |
| `network.getUserNetworks` | Q | authenticated |
| `network.inviteUserByMail` | M | authenticated |
| `network.ipv6` | M | authenticated |
| `network.managedRoutes` | M | authenticated |
| `network.mtu` | M | authenticated |
| `network.multiCast` | M | authenticated |
| `network.networkDescription` | M | authenticated |
| `network.networkName` | M | authenticated |
| `network.privatePublicNetwork` | M | authenticated |
| `network.setFlowRule` | M | authenticated |
| `networkMember.Tags` | M | authenticated |
| `networkMember.Update` | M | authenticated |
| `networkMember.UpdateDatabaseOnly` | M | authenticated |
| `networkMember.bulkDeleteStashed` | M | authenticated |
| `networkMember.create` | M | authenticated |
| `networkMember.delete` | M | authenticated |
| `networkMember.getAll` | Q | authenticated |
| `networkMember.getMemberAnotations` | Q | authenticated |
| `networkMember.getMemberById` | Q | authenticated |
| `networkMember.getMemberNotes` | Q | authenticated |
| `networkMember.getNotedMemberIds` | Q | authenticated |
| `networkMember.removeMemberAnotations` | M | authenticated |
| `networkMember.removePermanentlyDeleted` | M | authenticated |
| `networkMember.stash` | M | authenticated |
| `networkMember.updateMemberNotes` | M | authenticated |
| `org.addOrgWebhooks` | M | authenticated |
| `org.addUser` | M | authenticated |
| `org.changeUserRole` | M | authenticated |
| `org.createOrg` | M | admin |
| `org.createOrgNetwork` | M | authenticated |
| `org.deleteInvite` | M | authenticated |
| `org.deleteOrg` | M | admin |
| `org.deleteOrgWebhooks` | M | authenticated |
| `org.getAllOrg` | Q | admin |
| `org.getDefaultOrganizationNotificationTemplate` | M | authenticated |
| `org.getInvites` | Q | authenticated |
| `org.getLogs` | Q | authenticated |
| `org.getMessages` | Q | authenticated |
| `org.getOrgById` | Q | authenticated |
| `org.getOrgIdbyUserid` | Q | authenticated |
| `org.getOrgNotifications` | Q | authenticated |
| `org.getOrgUserRoleById` | Q | authenticated |
| `org.getOrgUsers` | Q | authenticated |
| `org.getOrganizationNotificationTemplate` | Q | authenticated |
| `org.getOrganizationSettings` | Q | authenticated |
| `org.getPlatformUsers` | Q | authenticated |
| `org.inviteUserByMail` | M | authenticated |
| `org.leave` | M | authenticated |
| `org.markMessagesAsRead` | M | authenticated |
| `org.preValidateUserInvite` | Q | public |
| `org.resendInvite` | M | authenticated |
| `org.sendMessage` | M | authenticated |
| `org.sendTestOrganizationNotification` | M | authenticated |
| `org.transferNetworkOwnership` | M | authenticated |
| `org.updateMeta` | M | authenticated |
| `org.updateOrganizationNotificationSettings` | M | authenticated |
| `org.updateOrganizationNotificationTemplate` | M | authenticated |
| `org.updateOrganizationSettings` | M | authenticated |
| `public.getWelcomeMessage` | Q | public |
| `public.registrationAllowed` | Q | public |
| `settings.getAdminOptions` | Q | authenticated |
| `settings.getAllOptions` | Q | authenticated |
| `settings.getPublicOptions` | Q | public |
