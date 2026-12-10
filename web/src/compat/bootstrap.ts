import type { User } from "./dto";
import type { Session } from "~/lib/authTypes";
import { apiFetch, readError } from "~/lib/http";
import { acceptSession } from "~/lib/authClient";
export interface Bootstrap {
  authenticated: boolean;
  user: User | null;
  session: Session | null;
  csrfToken?: string;
  orgIds: { id: string }[];
  oauthEnabled: boolean;
  oauthExclusiveLogin: boolean;
  enableRegistration: boolean;
}
export async function loadBootstrap(): Promise<Bootstrap> {
  const response = await apiFetch("/api/bootstrap");
  if (!response.ok) throw new Error((await readError(response)).message);
  const data = await response.json() as Bootstrap;
  if (typeof data.authenticated !== "boolean" || !Array.isArray(data.orgIds)) throw new Error("Invalid bootstrap response");
  acceptSession({ ...data, user: data.user || undefined, session: data.session || undefined });
  return data;
}
