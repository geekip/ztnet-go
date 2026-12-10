import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import App from "./App";
import type { Member, Network } from "./types";
import { setCSRFToken } from "./api";

const networkID = "abcdef1234000001";
const newNetworkID = "abcdef1234000002";
const memberID = "abcdef5678";
const csrf = "test-only-session-csrf";

interface Mutation {
  path: string;
  method: string;
  body: Record<string, any>;
}
let authenticated: boolean;
let networks: Network[];
let members: Member[];
let mutations: Mutation[];
let rejectStatus: number;
let rejectLogin: boolean;

function response(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => structuredClone(body),
  } as Response;
}

beforeEach(() => {
  window.location.hash = "";
  setCSRFToken();
  authenticated = false;
  rejectStatus = 0;
  rejectLogin = false;
  networks = [
    {
      id: networkID,
      name: "办公网络",
      private: true,
      mtu: 2800,
      routes: [],
      ipAssignmentPools: [],
      v4AssignMode: { zt: false },
    },
  ];
  members = [
    {
      id: memberID,
      nwid: newNetworkID,
      name: "待授权设备",
      authorized: false,
      ipAssignments: [],
      lastSeen: 1796880000000,
    },
  ];
  mutations = [];
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  vi.spyOn(window, "confirm").mockReturnValue(true);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
      const path = String(input)
        .replace(/^\/api/, "")
        .split("?")[0];
      const method = init?.method ?? "GET";
      const body = init?.body ? JSON.parse(String(init.body)) : {};
      if (path === "/health")
        return response({ status: "ok", version: "v0.1.0-alpha.1" });
      if (path === "/auth/session")
        return response(
          authenticated
            ? {
                authenticated: true,
                user: { username: "admin" },
                csrfToken: csrf,
              }
            : { authenticated: false },
        );
      if (path === "/auth/login") {
        if (rejectLogin)
          return response(
            {
              error: {
                code: "invalid_credentials",
                message: "用户名或密码不正确。",
              },
            },
            401,
          );
        authenticated = true;
        return response({
          authenticated: true,
          user: { username: "admin" },
          csrfToken: csrf,
        });
      }
      if (rejectStatus)
        return response(
          { error: { code: "unauthenticated", message: "登录已过期。" } },
          rejectStatus,
        );
      if (method !== "GET") {
        expect((init?.headers as Record<string, string>)["X-CSRF-Token"]).toBe(
          csrf,
        );
        expect(init?.credentials).toBe("same-origin");
        mutations.push({ path, method, body });
      }
      if (path === "/auth/logout" || path === "/auth/password") {
        authenticated = false;
        return response({ ok: true });
      }
      if (path === "/controller/status")
        return response({
          connected: true,
          controller: {
            address: "abcdef1234",
            version: "1.16.2",
            online: true,
          },
        });
      if (path === "/audit")
        return response({
          events: [
            {
              id: 1,
              actor: "admin",
              action: "auth.login",
              target: "admin",
              details: "",
              createdAt: "2026-12-10T08:00:00Z",
            },
          ],
        });
      if (path === "/networks" && method === "GET")
        return response({ networks });
      if (path === "/networks" && method === "POST") {
        const network = { ...body, id: newNetworkID, mtu: 2800 } as Network;
        networks.push(network);
        return response({ network });
      }
      const parts = path.split("/");
      if (parts[1] === "networks") {
        if (parts[3] === "members") {
          if (!parts[4]) return response({ members });
          const member = members.find((item) => item.id === parts[4]);
          if (method === "PATCH" && member) {
            Object.assign(member, body);
            return response({ member });
          }
          if (method === "DELETE") {
            members = members.filter((item) => item.id !== parts[4]);
            return response({ ok: true });
          }
        }
        const network = networks.find((item) => item.id === parts[2]);
        if (method === "PATCH" && network) {
          Object.assign(network, body);
          return response({ network });
        }
        if (method === "DELETE") {
          networks = networks.filter((item) => item.id !== parts[2]);
          return response({ ok: true });
        }
        return response({ network });
      }
      throw new Error(`Unexpected request: ${method} ${path}`);
    }),
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

async function login() {
  render(<App />);
  await screen.findByRole("heading", { name: "登录管理工作台" });
  fireEvent.change(screen.getByLabelText("用户名"), {
    target: { value: "admin" },
  });
  fireEvent.change(screen.getByLabelText("密码"), {
    target: { value: "sample-password-123" },
  });
  fireEvent.click(screen.getByRole("button", { name: "登录" }));
  await screen.findByRole("heading", { name: "网络概览" });
}

describe("administrator workflows", () => {
  it("creates a network, validates its routes, authorizes a node and stores member configuration with CSRF protection", async () => {
    await login();
    fireEvent.click(
      screen.getByRole("link", { name: "网络管理" }),
    );
    await screen.findByRole("heading", { name: "网络管理" });
    fireEvent.click(
      screen.getByRole("button", { name: "创建网络" }),
    );
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/网络名称/), {
      target: { value: "实验网络" },
    });
    fireEvent.click(within(dialog).getByLabelText(/自动分配 IPv4 地址/));
    fireEvent.change(within(dialog).getByLabelText(/IPv4 地址池/), {
      target: { value: "10.77.0.10 - 10.77.0.250" },
    });
    fireEvent.change(within(dialog).getByLabelText(/托管路由/), {
      target: { value: "not-a-cidr" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "创建网络" }),
    );
    expect(screen.getByRole("alert").textContent).toContain(
      "路由第 1 行格式不正确",
    );
    expect(mutations).toHaveLength(0);
    fireEvent.change(within(dialog).getByLabelText(/托管路由/), {
      target: { value: "10.77.0.0/24" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "创建网络" }),
    );
    await screen.findByRole("heading", { name: "实验网络" });
    expect(mutations[0]).toEqual({
      path: "/networks",
      method: "POST",
      body: {
        name: "实验网络",
        private: true,
        routes: [{ target: "10.77.0.0/24", via: null }],
        ipAssignmentPools: [
          { ipRangeStart: "10.77.0.10", ipRangeEnd: "10.77.0.250" },
        ],
        v4AssignMode: { zt: true },
      },
    });
    const authorization = await screen.findByRole("switch", {
      name: "授权 待授权设备",
    });
    expect(authorization.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(authorization);
    await waitFor(() =>
      expect(
        screen
          .getByRole("switch", { name: "授权 待授权设备" })
          .getAttribute("aria-checked"),
      ).toBe("true"),
    );
    fireEvent.click(
      screen.getByRole("button", { name: "编辑成员 待授权设备" }),
    );
    fireEvent.change(screen.getByLabelText("设备名称"), {
      target: { value: "办公室网关" },
    });
    fireEvent.change(screen.getByLabelText("备注"), {
      target: { value: "测试备注" },
    });
    fireEvent.change(screen.getByLabelText(/分配的虚拟 IP/), {
      target: { value: "10.77.0.20" },
    });
    fireEvent.click(screen.getByLabelText(/禁用自动分配 IP/));
    fireEvent.click(screen.getByRole("button", { name: "保存成员" }));
    await screen.findByRole("button", { name: "编辑成员 办公室网关" });
    expect(members[0]).toMatchObject({
      name: "办公室网关",
      note: "测试备注",
      ipAssignments: ["10.77.0.20"],
      noAutoAssignIps: true,
      authorized: true,
    });
    fireEvent.click(screen.getByRole("tab", { name: "网络配置" }));
    fireEvent.change(screen.getByLabelText("MTU"), {
      target: { value: "1420" },
    });
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await screen.findByText("网络配置已保存。");
    expect(networks[1].mtu).toBe(1420);
    fireEvent.click(
      screen.getByRole("link", { name: "网络管理" }),
    );
    await screen.findByRole("heading", { name: "网络管理" });
    fireEvent.click(
      await screen.findByRole("button", { name: "删除网络 实验网络" }),
    );
    await waitFor(() => expect(networks).toHaveLength(1));
    expect(window.confirm).toHaveBeenCalledOnce();
  });

  it("rejects mismatched passwords locally and returns to login after a successful password change", async () => {
    await login();
    fireEvent.click(
      screen.getByRole("link", { name: "账号设置" }),
    );
    await screen.findByRole("heading", { name: "账号设置" });
    fireEvent.change(screen.getByLabelText("当前密码"), {
      target: { value: "sample-password-123" },
    });
    fireEvent.change(screen.getByLabelText(/^新密码/), {
      target: { value: "updated-password-456" },
    });
    fireEvent.change(screen.getByLabelText("确认新密码"), {
      target: { value: "not-the-same-password" },
    });
    fireEvent.click(screen.getByRole("button", { name: "更新密码" }));
    expect(screen.getByRole("alert").textContent).toContain(
      "两次输入的新密码不一致",
    );
    expect(mutations).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("确认新密码"), {
      target: { value: "updated-password-456" },
    });
    fireEvent.click(screen.getByRole("button", { name: "更新密码" }));
    await screen.findByRole("heading", { name: "登录管理工作台" });
    expect(screen.getByText("密码已更新，请使用新密码登录。")).toBeTruthy();
    expect(mutations[0].path).toBe("/auth/password");
  });

  it("returns to login when the server expires the session", async () => {
    await login();
    rejectStatus = 401;
    fireEvent.click(
      screen.getByRole("link", { name: "操作记录" }),
    );
    await screen.findByRole("heading", { name: "登录管理工作台" });
    expect(screen.getByText("登录状态已失效，请重新登录。")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "网络管理" })).toBeNull();
  });

  it("shows login errors without granting an authenticated UI", async () => {
    rejectLogin = true;
    render(<App />);
    await screen.findByRole("heading", { name: "登录管理工作台" });
    fireEvent.change(screen.getByLabelText("用户名"), {
      target: { value: "admin" },
    });
    fireEvent.change(screen.getByLabelText("密码"), {
      target: { value: "wrong-password" },
    });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "用户名或密码不正确",
    );
    expect(
      screen.queryByRole("heading", { name: "网络概览" }),
    ).toBeNull();
  });
});
