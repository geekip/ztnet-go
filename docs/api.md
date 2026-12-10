# HTTP API contract (v0.1 alpha)

Base: `/api`; JSON; same-origin browser requests. Cookie session `ztnet_session`, HttpOnly, SameSite=Strict. Authenticated mutations require `X-CSRF-Token`. Errors: `{"error":{"code":"...","message":"..."}}`. ZeroTier token never leaves the server.

| Method/path | Body | Response |
|---|---|---|
| GET /health | | {status:"ok",version:string} |
| GET /auth/session | | {authenticated:boolean,user?:{username:string},csrfToken?:string} |
| POST /auth/login | {username,password} | {authenticated:true,user:{username},csrfToken} |
| POST /auth/logout | {} | {ok:true} |
| POST /auth/password | {currentPassword,newPassword} | {ok:true}; sessions revoked |
| GET /controller/status | | {connected:true,controller:ZeroTierStatus} |
| GET /networks | | {networks:Network[]} |
| POST /networks | {name,private?,routes?,ipAssignmentPools?,v4AssignMode?} | {network:Network} |
| GET /networks/{nwid} | | {network:Network} |
| PATCH /networks/{nwid} | {name?,private?,mtu?,multicastLimit?,enableBroadcast?,allowPassiveBridging?,routes?,ipAssignmentPools?,v4AssignMode?} | {network:Network} |
| DELETE /networks/{nwid} | | {ok:true} |
| GET /networks/{nwid}/members | | {members:Member[]} |
| PATCH /networks/{nwid}/members/{nodeid} | {authorized?,ipAssignments?,noAutoAssignIps?,activeBridge?,name?,note?} | {member:Member} |
| DELETE /networks/{nwid}/members/{nodeid} | | {ok:true} |
| GET /audit?limit=50 | | {events:AuditEvent[]} |

Network: ZeroTier object with id (16 lower-case hex), name, private, mtu, routes:[{target:CIDR,via:IP|null}], ipAssignmentPools:[{ipRangeStart:IP,ipRangeEnd:IP}], v4AssignMode:{zt:boolean}. Member: ZeroTier object with id (10 lower-case hex), nwid, authorized, ipAssignments:string[], noAutoAssignIps, activeBridge; server adds name/note from SQLite. Optional lastSeen/lastOnline timestamps are Unix milliseconds. No claim is made about peer-to-peer reachability between arbitrary remote members.

AuditEvent: {id:number,actor:string,action:string,target:string,details:string,createdAt:string RFC3339}.

Configuration:
```json
{
  "http": {"listen":"127.0.0.1:3000","secure_cookie":false},
  "database": {"path":"./data/ztnet.db"},
  "zerotier": {"url":"http://127.0.0.1:9993","token_file":"/var/lib/zerotier-one/authtoken.secret","timeout_seconds":10}
}
```
Relative file paths resolve against the configuration file directory.

CLI: `ztnet-go serve --config config.json`; `ztnet-go admin create --config config.json --username admin --password-stdin`; `ztnet-go admin reset-password --config config.json --username admin --password-stdin`; `ztnet-go version`. Admin passwords are 12–128 bytes. No default admin password, registration endpoint, or bundled ZeroTier core.
