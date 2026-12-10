import { useEffect, useSyncExternalStore } from "react";
import type { User } from "~/compat/dto";
import { apiFetch, readError, setCSRFToken, type ServerError } from "./http";

export interface SessionPayload {
  authenticated: boolean;
  user?: User;
  session?: { user: User; expires?: string };
  csrfToken?: string;
}
interface AuthState { user: User | null; ready: boolean; revision: number; error: ServerError | null }
let state: AuthState = { user: null, ready: false, revision: 0, error: null };
const listeners = new Set<() => void>();
const notify = () => listeners.forEach((listener) => listener());
const subscribe = (listener: () => void) => { listeners.add(listener); return () => listeners.delete(listener); };
export function useAuthState() { return useSyncExternalStore(subscribe, () => state); }
export function acceptSession(payload: SessionPayload, changed = false) {
  setCSRFToken(payload.csrfToken);
  state = { user: payload.authenticated ? payload.user || payload.session?.user || null : null, ready: true,
    revision: state.revision + Number(changed), error: null };
  notify();
}
export function clearSession() { acceptSession({ authenticated: false }, !!state.user); }
if (typeof window !== "undefined") window.addEventListener("ztnet:session-expired", clearSession);

let pending: Promise<{ data: { user: User } | null; error: ServerError | null }> | undefined;
export function getSession() {
  if (pending) return pending;
  pending = (async () => {
    try {
      const response = await apiFetch("/api/auth/session");
      if (!response.ok) {
        const error = await readError(response);
        state = { ...state, ready: true, error }; notify();
        return { data: null, error };
      }
      const body = await response.json() as SessionPayload;
      acceptSession(body);
      return { data: state.user ? { user: state.user } : null, error: null };
    } catch (cause) {
      const error = { message: cause instanceof Error ? cause.message : "Unable to load the session" };
      state = { ...state, ready: true, error }; notify();
      return { data: null, error };
    } finally { pending = undefined; }
  })();
  return pending;
}
export function useSession() {
  const current = useAuthState();
  useEffect(() => { if (!current.ready) void getSession(); }, [current.ready]);
  return { data: current.user ? { user: current.user } : null, isPending: !current.ready, error: current.error, refetch: getSession };
}
type Callbacks = { fetchOptions?: { headers?: Record<string, string>; onSuccess?: () => void | Promise<void> } };
const signIn = {
  async email(input: { email: string; password: string } & Callbacks) {
    const response = await apiFetch("/api/auth/login", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username: input.email, email: input.email, password: input.password,
        totpCode: input.fetchOptions?.headers?.["x-totp-code"] }),
    });
    if (!response.ok) return { data: null, error: await readError(response) };
    const body = await response.json() as SessionPayload;
    acceptSession(body, true);
    await input.fetchOptions?.onSuccess?.();
    return { data: body, error: null };
  },
  async social(input: { provider: string; callbackURL?: string; errorCallbackURL?: string }) {
    const response = await apiFetch("/api/auth/sign-in/social", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(input),
    });
    if (!response.ok) return { data: null, error: await readError(response) };
    const data = await response.json() as { url: string };
    const target = new URL(data.url, window.location.origin);
    if (!["http:", "https:"].includes(target.protocol)) return { data: null, error: { message: "Invalid OAuth redirect URL" } };
    window.location.assign(target.href);
    return { data, error: null };
  },
};
export async function signOut(options: Callbacks = {}) {
  const response = await apiFetch("/api/auth/logout", { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  if (!response.ok) return { error: await readError(response) };
  clearSession();
  await options.fetchOptions?.onSuccess?.();
  return { error: null };
}
export const authClient = { signIn, signOut, useSession, getSession };
export { signIn };
