import type { User } from "~/compat/dto";
export type SessionUser = User & { deviceId?: string };
export interface Session { user: SessionUser; expires: string }
