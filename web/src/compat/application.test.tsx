import { act, configure, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import superjson from "superjson";
import { Providers } from "~/main";
import Application, { availableRoutes } from "./application";
import { acceptSession } from "~/lib/authClient";
import { useAsideChatStore, useModalStore, useSocketStore } from "~/utils/store";
import { readRoute, resolveHref } from "./router";

configure({ asyncUtilTimeout: 5000 });

type Call = { path: string; method: string; input: Record<string, unknown>; csrf: string | null };
class FakeEvents {
  static instances: FakeEvents[] = [];
  handlers = new Map<string, ((event: MessageEvent<string>) => void)[]>();
  onopen?: () => void;
  onerror?: () => void;
  closed = false;
  constructor(public url: string) { FakeEvents.instances.push(this); queueMicrotask(() => this.onopen?.()); }
  addEventListener(name: string, listener: (event: MessageEvent<string>) => void) { this.handlers.set(name, [...(this.handlers.get(name) || []), listener]); }
  close() { this.closed = true; }
  emit(name: string, data: unknown) { this.handlers.get(name)?.forEach((fn) => fn(new MessageEvent("message", { data: JSON.stringify(data) }))); }
}
let signedIn: boolean;
let calls: Call[];
let members: ReturnType<typeof makeMember>[];
let network: ReturnType<typeof makeNetwork>;
let orgs: Record<string, unknown>[];
let messages: Record<string, unknown>[];
let bootstrapFailure: boolean;
let failNetworkAuthorization: boolean;
const nwid = "0123456789abcdef";
const user = {
  id: "user-admin", name: "Admin", email: "admin@example.test", role: "ADMIN", emailVerified: true, requestChangePassword: false,
  isActive: true, twoFactorEnabled: false, firstTime: false, userGroupId: null, createdAt: new Date("2026-01-01T00:00:00Z"),
  options: { ztCentralApiKey: "", ztCentralApiUrl: "https://api.zerotier.com/api/v1", deAuthorizeWarning: false },
  memberOfOrgs: [{ id: "org-1", orgName: "Example team", ownerId: "user-admin" }], UserDevice: [], _count: { network: 1 },
};
function makeMember() { return { id: "aabbccddee", nodeid: 1, address: "aabbccddee", name: "alpine-node", description: "", nwid,
  authorized: false, activeBridge: false, noAutoAssignIps: false, ipAssignments: ["10.42.0.2"], conStatus: 0,
  creationTime: 1_765_000_000_000, lastSeen: 1_765_000_000_000, notations: [], tags: [], capabilities: [], peers: {},
  vMajor: 1, vMinor: 16, vRev: 2, vProto: 12, hidden: false, deleted: false, permanentlyDeleted: false, revision: 1,
}; }
function makeNetwork() { return { id: nwid, nwid, name: "Branch LAN", description: "Private network", authorId: user.id, private: true,
  routes: [{ target: "10.42.0.0/24", via: null }], ipAssignmentPools: [{ ipRangeStart: "10.42.0.2", ipRangeEnd: "10.42.0.254" }],
  v4AssignMode: { zt: true }, v6AssignMode: { "6plane": false, rfc4193: false, zt: false },
  dns: { domain: "", servers: [] }, mtu: 2800, multicastLimit: 32, enableBroadcast: true, autoAssignIp: true,
  creationTime: 1_765_000_000_000, tagsByName: {}, capabilitiesByName: {}, tags: [], capabilities: [], duplicateRoutes: [],
  networkMembers: [], memberCounts: { authorized: 0, total: 1, display: "0 (1)" }, flowRule: "accept;",
}; }
function json(data: unknown, status = 200) { return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } }); }
function responseFor(path: string, input: Record<string, unknown>): unknown {
  switch (path) {
    case "settings.getPublicOptions": return { siteName: "ZTNET Test" };
    case "settings.getAllOptions": return { siteName: "ZTNET Test", enablePersonalNetworks: true, memberStatusLogEnabled: false, memberStatusLogConnectionChanges: false };
    case "settings.getAdminOptions":
    case "public.registrationAllowed": return { enableRegistration: true, oauthExclusiveLogin: false, oauthAllowNewUsers: true };
    case "public.getWelcomeMessage": return { welcomeMessageTitle: null, welcomeMessageBody: null };
    case "auth.me": return user;
    case "admin.unlinkedNetwork": return [];
    case "network.getUserNetworks": return [network];
    case "network.createNetwork": return network;
    case "network.getNetworkById": return { network, memberCount: members.length, authorizedMemberCount: members.filter((m) => m.authorized).length,
      zombieMembers: [], permanentlyDeletedMembers: [], memberLimit: null, canChangeNetworkConfig: true, canRemovePermanentlyDeleted: true };
    case "network.getNetworkMembers": return { members, totalCount: members.length, authorizedCount: members.filter((m) => m.authorized).length };
    case "network.getFlowRule": return "accept;";
    case "network.getAnotation":
    case "networkMember.getMemberAnotations": return [];
    case "networkMember.getNotedMemberIds": return { memberIds: [], canView: true };
    case "networkMember.Update": Object.assign(members[0], input.updateParams); return members[0];
    case "network.networkName": Object.assign(network, input.updateParams); return network;
    case "org.getOrgNotifications": return {};
    case "org.getOrgIdbyUserid": return orgs;
    case "org.getAllOrg": return orgs;
    case "admin.getOrganizationQuotas": return [];
    case "org.createOrg": {
      const org = { id: "org-created", orgName: input.orgName, description: input.orgDescription, networks: [], users: [] };
      orgs = [...orgs, org]; return org;
    }
    case "org.getOrgById": return { id: "org-1", orgName: "Example team", networks: [], users: [user], invitations: [], settings: {}, userRoles: [], webhooks: [], maxNetworks: null, maxMembersPerNetwork: null };
    case "org.getOrgUsers": return [user];
    case "org.getOrgUserRoleById": return { userId: user.id, organizationId: "org-1", role: "ADMIN" };
    case "org.getMessages": return messages;
    case "org.getLogs": return [];
    case "org.markMessagesAsRead": return { success: true };
    case "org.sendMessage": return { success: true };
    default: throw new Error(`Unhandled fixture procedure: ${path}`);
  }
}
async function mockFetch(input: RequestInfo | URL, init?: RequestInit) {
  const url = new URL(String(input), window.location.origin);
  const method = init?.method || "GET";
  if (url.pathname === "/api/bootstrap") {
    if (bootstrapFailure) return json({ error: { message: "Database temporarily unavailable" } }, 503);
    return json({ authenticated: signedIn, user: signedIn ? user : null, session: signedIn ? { user, expires: "2027-01-01T00:00:00Z" } : null,
      csrfToken: signedIn ? "test-csrf" : undefined, orgIds: signedIn ? [{ id: "org-1" }] : [], oauthEnabled: false, oauthExclusiveLogin: false, enableRegistration: true });
  }
  if (url.pathname === "/api/auth/login") {
    const body = JSON.parse(String(init?.body)); calls.push({ path: "auth/login", input: body, method, csrf: new Headers(init?.headers).get("X-CSRF-Token") });
    if (body.password !== "valid-password") return json({ error: { message: "Invalid credentials" } }, 401);
    signedIn = true; return json({ authenticated: true, user, csrfToken: "test-csrf" });
  }
  if (url.pathname === "/api/auth/session") return json({ authenticated: signedIn, user: signedIn ? user : null, csrfToken: signedIn ? "test-csrf" : undefined });
  if (url.pathname.startsWith("/api/trpc/")) {
    const paths = decodeURIComponent(url.pathname.slice("/api/trpc/".length)).split(",");
    const encoded = JSON.parse(method === "POST" ? String(init?.body) : url.searchParams.get("input") || "{}");
    const results = paths.map((path, index) => {
      const decoded = encoded[index] ? superjson.deserialize(encoded[index]) : undefined;
      const params = (decoded || {}) as Record<string, unknown>;
      calls.push({ path, input: params, method, csrf: new Headers(init?.headers).get("X-CSRF-Token") });
      if (path === "network.getUserNetworks" && failNetworkAuthorization) {
        signedIn = false;
        return { error: superjson.serialize({ message: "Session expired", code: -32001, data: { code: "UNAUTHORIZED", httpStatus: 401, path } }) };
      }
      return { result: { data: superjson.serialize(responseFor(path, params)) } };
    });
    return json(results, failNetworkAuthorization && paths.includes("network.getUserNetworks") ? 207 : 200);
  }
  throw new Error(`Unhandled fixture HTTP path: ${url.pathname}`);
}
function open(path: string) { window.history.replaceState({}, "", path); }
function show() { return render(<Providers><Application /></Providers>); }
beforeEach(() => {
  localStorage.clear(); signedIn = true; calls = []; network = makeNetwork(); members = [makeMember()]; orgs = []; messages = [];
  bootstrapFailure = false; failNetworkAuthorization = false; FakeEvents.instances = [];
  acceptSession({ authenticated: false }, true);
  useModalStore.getState().closeModal(); useSocketStore.getState().cleanupSocket();
  useSocketStore.setState({ messages: {}, notifications: {}, hasNewMessages: {} }); useAsideChatStore.setState({ openChats: [] });
  vi.stubGlobal("fetch", vi.fn(mockFetch)); vi.stubGlobal("EventSource", FakeEvents);
  open("/network");
});
afterEach(() => { useSocketStore.getState().cleanupSocket(); vi.unstubAllGlobals(); });

describe("upstream ZTNET SPA integration", () => {
  it("uses the original login, creates a network, authorizes a member and receives SSE updates", async () => {
    signedIn = false; open("/auth/login"); const actor = userEvent.setup(); show();
    await actor.type(await screen.findByLabelText("Username or email"), "admin");
    await actor.type(screen.getByLabelText("Password"), "valid-password");
    await actor.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByText("Branch LAN");
    expect(calls.find((call) => call.path === "auth/login")?.input.username).toBe("admin");
    await actor.click(screen.getByRole("button", { name: /create a network/i }));
    await waitFor(() => expect(window.location.pathname).toBe(`/network/${nwid}`));
    const member = await screen.findByDisplayValue("alpine-node", {}, { timeout: 5000 });
    const row = member.closest("tr"); expect(row).not.toBeNull();
    const authorized = within(row).getByRole("checkbox");
    await actor.click(authorized);
    await waitFor(() => expect(calls.some((call) => call.path === "networkMember.Update" && (call.input.updateParams as { authorized: boolean }).authorized)).toBe(true));
    expect(calls.filter((call) => call.method === "POST" && call.path !== "auth/login").every((call) => call.csrf === "test-csrf")).toBe(true);
    members[0] = { ...members[0], name: "node-updated-live" };
    await act(async () => FakeEvents.instances.filter((source) => !source.closed).forEach((source) => source.emit("network-members", { nwid })));
    await screen.findByDisplayValue("node-updated-live");
  }, 15_000);

  it("retains the administration menus, organization form and dark theme", async () => {
    open("/admin?tab=organization"); const actor = userEvent.setup(); show();
    await screen.findByRole("tab", { name: "Backup & Restore" });
    expect(screen.getByRole("tab", { name: "ZT Controller" })).toBeTruthy();
    await actor.click(screen.getByRole("button", { name: "Create" }));
    const name = document.querySelector<HTMLInputElement>('input[name="orgName"]');
    expect(name).not.toBeNull();
    await actor.type(name, "Engineering");
    await actor.click(screen.getByRole("button", { name: "Submit" }));
    await waitFor(() => expect(calls.some((call) => call.path === "org.createOrg" && call.input.orgName === "Engineering")).toBe(true));
    await actor.click(screen.getByText("DARK", { selector: "li a" }));
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("dark"));
    expect(availableRoutes).toContain("/organization/[orgid]/admin/webhooks");
    expect(availableRoutes).toContain("/auth/mfaRecovery/reset");
  }, 15_000);

  it("submits organization chat and renders an authorized SSE message", async () => {
    open("/organization/org-1"); const actor = userEvent.setup(); show();
    const input = await screen.findByPlaceholderText("Type a message...");
    await act(async () => useAsideChatStore.getState().toggleChat("org-1"));
    await actor.type(input, "Hello team");
    fireEvent.submit(input.closest("form"));
    await waitFor(() => expect(calls.some((call) => call.path === "org.sendMessage" && call.input.message === "Hello team")).toBe(true));
    await act(async () => FakeEvents.instances.filter((source) => !source.closed).forEach((source) => source.emit("organization-message", {
      organizationId: "org-1", message: { id: 1, organizationId: "org-1", content: "Live reply", createdAt: "2026-01-01T00:00:00Z", user: { id: user.id, name: "Admin", email: user.email } },
    })));
    await screen.findByText("Live reply");
  }, 15_000);

  it("supports Chinese locale routing without losing queries or network parameters", async () => {
    signedIn = false; open("/zh/auth/login?callback=network"); show();
    await screen.findByLabelText("用户名或电子邮箱");
    expect(document.documentElement.lang).toBe("zh");
    expect(resolveHref({ pathname: "/organization/[orgid]/[id]", query: { orgid: "org-1", id: nwid, tab: "members" } })).toBe(`/zh/organization/org-1/${nwid}?tab=members`);
    expect(readRoute(`/ua/organization/org-1/${nwid}?tab=members`).query).toEqual({ orgid: "org-1", id: nwid, tab: "members" });
  });

  it("shows backend bootstrap errors and recovers through retry", async () => {
    bootstrapFailure = true; const actor = userEvent.setup(); show();
    await screen.findByRole("button", { name: "Retry" }, { timeout: 4000 });
    bootstrapFailure = false;
    await actor.click(screen.getByRole("button", { name: "Retry" }));
    await screen.findByText("Branch LAN");
  });

  it("returns to login when a Go tRPC batch reports an expired session with HTTP 207", async () => {
    failNetworkAuthorization = true; show();
    await screen.findByLabelText("Username or email");
    expect(window.location.pathname).toBe("/auth/login");
  }, 10_000);
});
