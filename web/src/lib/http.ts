let csrfToken = "";
export const getCSRFToken = () => csrfToken;
export const setCSRFToken = (token = "") => { csrfToken = token; };

/** Central same-origin transport for REST, tRPC and file uploads. */
export async function apiFetch(input: RequestInfo | URL, init: RequestInit = {}) {
  const target = input instanceof Request ? input.url : String(input);
  const url = new URL(target, window.location.origin);
  if (url.origin !== window.location.origin) throw new Error("Cross-origin API requests are not allowed");
  const headers = new Headers(input instanceof Request ? input.headers : undefined);
  new Headers(init.headers).forEach((value, key) => headers.set(key, value));
  const method = (init.method || (input instanceof Request ? input.method : "GET")).toUpperCase();
  if (csrfToken && !["GET", "HEAD", "OPTIONS"].includes(method)) headers.set("X-CSRF-Token", csrfToken);
  const response = await fetch(input, { ...init, method, headers, credentials: "same-origin" });
  if (response.status === 401 && !["/api/auth/login", "/api/auth/session"].includes(url.pathname)) {
    window.dispatchEvent(new Event("ztnet:session-expired"));
  }
  return response;
}

export interface ServerError { message: string; code?: string; status?: number }
export async function readError(response: Response): Promise<ServerError> {
  const body: unknown = await response.json().catch(() => null);
  if (body && typeof body === "object" && "error" in body) {
    const error = body.error;
    if (typeof error === "string") return { message: error, status: response.status };
    if (error && typeof error === "object" && "message" in error) {
      return { message: String(error.message), code: "code" in error ? String(error.code) : undefined, status: response.status };
    }
  }
  return { message: `Request failed (${response.status})`, status: response.status };
}
