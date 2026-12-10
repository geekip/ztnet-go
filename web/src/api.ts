let csrfToken = "";

export function setCSRFToken(token = "") {
  csrfToken = token;
}

export class APIError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
    this.name = "APIError";
  }
}

export async function request<T>(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<T> {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), 45_000);
  try {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    if (method !== "GET" && csrfToken) headers["X-CSRF-Token"] = csrfToken;
    const response = await fetch(`/api${path}`, {
      method,
      headers,
      credentials: "same-origin",
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: controller.signal,
    });
    let payload: any;
    try {
      payload = await response.json();
    } catch {
      payload = {};
    }
    if (!response.ok) {
      const code = String(payload.error?.code ?? "request_failed");
      const message = String(
        payload.error?.message ?? `请求失败（HTTP ${response.status}）`,
      );
      if (
        (response.status === 401 || response.status === 403) &&
        path !== "/auth/login" &&
        path !== "/auth/session"
      ) {
        window.dispatchEvent(new CustomEvent("session-expired"));
      }
      throw new APIError(response.status, code, message);
    }
    return payload as T;
  } catch (error) {
    if (error instanceof APIError) throw error;
    if (error instanceof DOMException && error.name === "AbortError")
      throw new Error("请求超时，请稍后重试。");
    throw new Error("无法连接管理服务，请检查网络后重试。");
  } finally {
    window.clearTimeout(timeout);
  }
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "操作未完成，请重试。";
}
