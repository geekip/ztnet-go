export interface Session {
  authenticated: boolean;
  user?: { username: string };
  csrfToken?: string;
}

export interface Network {
  id: string;
  name?: string;
  private: boolean;
  mtu?: number;
  multicastLimit?: number;
  enableBroadcast?: boolean;
  allowPassiveBridging?: boolean;
  routes?: { target: string; via: string | null }[];
  ipAssignmentPools?: { ipRangeStart: string; ipRangeEnd: string }[];
  v4AssignMode?: { zt?: boolean };
}

export interface Member {
  id: string;
  nwid?: string;
  name?: string;
  note?: string;
  authorized?: boolean;
  ipAssignments?: string[];
  noAutoAssignIps?: boolean;
  activeBridge?: boolean;
  lastSeen?: number;
  lastOnline?: number;
  physicalAddress?: string;
}

export interface AuditEvent {
  id: number;
  actor: string;
  action: string;
  target: string;
  details: string;
  createdAt: string;
}

export interface ControllerStatus {
  connected: boolean;
  controller: {
    address?: string;
    version?: string;
    online?: boolean;
    tcpFallbackActive?: boolean;
  };
}

export type NetworkPatch = Pick<
  Network,
  "name" | "private" | "mtu" | "routes" | "ipAssignmentPools" | "v4AssignMode"
>;
