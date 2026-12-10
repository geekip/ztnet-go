import { httpBatchLink } from "@trpc/client";
import { createTRPCReact } from "@trpc/react-query";
import superjson from "superjson";
import type { ClientRouter } from "~/compat/procedures";
import { apiFetch, getCSRFToken } from "~/lib/http";

export const api = createTRPCReact<ClientRouter>();
export function createAPIClient() {
  return api.createClient({ links: [httpBatchLink({
    url: "/api/trpc", transformer: superjson,
    headers: () => getCSRFToken() ? { "X-CSRF-Token": getCSRFToken() } : {},
    fetch: (url, options) => apiFetch(url, options as RequestInit),
  })] });
}
export type { ProcedureInputs as RouterInputs, ProcedureOutputs as RouterOutputs } from "~/compat/procedures";
