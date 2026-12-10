/** Browser-only data contracts derived from ZTNET ecca2cabed92aa6ef964561c03df7808ab4ec82a. No Prisma client or server code. */
export type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue };
export namespace Prisma { export type JsonValue = import("./dto").JsonValue; }
export const Role = {READ_ONLY: "READ_ONLY", USER: "USER", MODERATOR: "MODERATOR", ADMIN: "ADMIN"} as const;
export type Role = typeof Role[keyof typeof Role];
export const MemberConnectionStatus = {OFFLINE: "OFFLINE", DIRECT: "DIRECT", RELAY: "RELAY"} as const;
export type MemberConnectionStatus = typeof MemberConnectionStatus[keyof typeof MemberConnectionStatus];
export const AccessLevel = {READ_ONLY: "READ_ONLY", WRITE: "WRITE", ADMINISTRATIVE: "ADMINISTRATIVE"} as const;
export type AccessLevel = typeof AccessLevel[keyof typeof AccessLevel];
export interface GlobalOptions {
  id: number;
  siteName: string;
  enableRegistration: boolean;
  firstUserRegistration: boolean;
  enablePersonalNetworks: boolean;
  memberStatusLogEnabled: boolean;
  memberStatusLogRetentionDays: number;
  memberStatusLogSampleInterval: number;
  memberStatusLogConnectionChanges: boolean;
  activityLogRetentionDays: number | null;
  smtpHost: string | null;
  smtpPort: string;
  smtpEmail: string | null;
  smtpFromName: string | null;
  smtpUsername: string | null;
  smtpPassword: string | null;
  smtpUseSSL: boolean;
  smtpSecure: boolean;
  smtpRequireTLS: boolean;
  smtpIgnoreTLS: boolean;
  smtpEncryption: string;
  smtpUseAuthentication: boolean;
  inviteUserTemplate: JsonValue | null;
  inviteAdminTemplate: JsonValue | null;
  inviteOrganizationTemplate: JsonValue | null;
  forgotPasswordTemplate: JsonValue | null;
  verifyEmailTemplate: JsonValue | null;
  notificationTemplate: JsonValue | null;
  newDeviceNotificationTemplate: JsonValue | null;
  deviceIpChangeNotificationTemplate: JsonValue | null;
  userRegistrationNotification: boolean;
  welcomeMessageEnabled: boolean;
  welcomeMessageTitle: string | null;
  welcomeMessageBody: string | null;
  customPlanetUsed: boolean;
  planetId: number | null;
}
export interface Planet {
  id: number;
  plID: bigint | number;
  plBirth: bigint | number;
  plRecommend: boolean;
}
export interface RootNodes {
  id: number;
  PlanetId: number;
  comments: string | null;
  identity: string;
  endpoints: JsonValue;
}
export interface network_members {
  nodeid: number;
  id: string;
  nwid: string;
  lastSeen: Date | null;
  authorized: boolean | null;
  physicalAddress: string | null;
  online: boolean | null;
  deleted: boolean | null;
  permanentlyDeleted: boolean | null;
  name: string | null;
  description: string | null;
  address: string | null;
  creationTime: Date;
  ipAssignments: (string)[];
  noAutoAssignIps: boolean;
  activeBridge: boolean;
  revision: number | null;
  vMajor: number | null;
  vMinor: number | null;
  vRev: number | null;
  vProto: number | null;
  controllerConfig: JsonValue | null;
  statusLogSince: Date | null;
}
export interface MemberStatusEvent {
  id: number;
  address: string;
  fromStatus: MemberConnectionStatus;
  toStatus: MemberConnectionStatus;
  physicalAddress: string | null;
  createdAt: Date;
}
export interface MemberStatusState {
  address: string;
  status: MemberConnectionStatus;
  physicalAddress: string | null;
  pendingStatus: MemberConnectionStatus | null;
  pendingSince: Date | null;
  updatedAt: Date;
}
export interface network {
  nwid: string;
  name: string | null;
  description: string | null;
  creationTime: Date | null;
  lastModifiedTime: Date | null;
  flowRule: string | null;
  autoAssignIp: boolean | null;
  authorId: string | null;
  tagsByName: JsonValue | null;
  capabilitiesByName: JsonValue | null;
  organizationId: string | null;
}
export interface Routes {
  id: string;
  target: string;
  via: string | null;
  networkId: string;
  notes: string | null;
}
export interface Notation {
  id: number;
  name: string;
  color: string | null;
  description: string | null;
  creationTime: Date;
  updatedTime: Date;
  isActive: boolean;
  nwid: string;
  icon: string | null;
  orderIndex: number | null;
  visibility: string | null;
}
export interface NetworkMemberNotation {
  notationId: number;
  nodeid: number;
}
export interface NetworkMemberNote {
  nodeid: number;
  notes: string;
  updatedAt: Date;
  updatedById: string | null;
}
export interface UserOptions {
  id: number;
  userId: string;
  useNotationColorAsBg: boolean | null;
  showNotationMarkerInTableRow: boolean | null;
  ztCentralApiKey: string | null;
  ztCentralApiUrl: string | null;
  localControllerUrl: string | null;
  deAuthorizeWarning: boolean | null;
  addMemberIdAsName: boolean | null;
  renameNodeGlobally: boolean | null;
  newDeviceNotification: boolean | null;
  deviceIpChangeNotification: boolean | null;
  apiRateLimitNotification: boolean | null;
  failedLoginNotification: boolean | null;
}
export interface UserGroup {
  id: number;
  name: string;
  description: string | null;
  maxNetworks: number;
  accessLevel: AccessLevel;
  isDefault: boolean;
  expiresAt: Date | null;
}
export interface APIToken {
  id: string;
  name: string;
  token: string;
  userId: string;
  apiAuthorizationType: JsonValue;
  createdAt: Date;
  expiresAt: Date | null;
  isActive: boolean;
}
export interface User {
  id: string;
  name: string;
  email: string;
  emailVerified: boolean;
  lastLogin: Date;
  lastseen: Date | null;
  online: boolean | null;
  role: Role;
  image: string | null;
  firstTime: boolean;
  twoFactorEnabled: boolean;
  failedLoginAttempts: number;
  lastFailedLoginAttempt: Date | null;
  requestChangePassword: boolean;
  userGroupId: number | null;
  expiresAt: Date | null;
  isActive: boolean;
  createdAt: Date;
  updatedAt: Date;
}
export interface UserDevice {
  id: string;
  userId: string;
  userAgent: string;
  deviceType: string;
  ipAddress: string | null;
  location: string | null;
  deviceId: string;
  browser: string;
  browserVersion: string;
  os: string;
  osVersion: string;
  lastActive: Date;
  isActive: boolean;
  createdAt: Date;
}
export interface Invitation {
  secret?: string | null;
  id: number;
  token: string;
  used: boolean;
  email: string | null;
  groupId: string | null;
  userGroupId: number | null;
  url: string;
  expiresAt: Date;
  mailSentAt: Date | null;
  timesCanUse: number;
  timesUsed: number;
  invitedById: string;
  createdAt: Date;
  role: Role;
  require2FA: boolean;
}
export interface OrganizationInvitation {
  id: string;
  invitationId: number;
  organizationId: string;
}
export interface Organization {
  id: string;
  createdAt: Date;
  ownerId: string;
  orgName: string;
  description: string | null;
  isActive: boolean;
  require2FA: boolean;
  maxNetworks: number | null;
  maxMembersPerNetwork: number | null;
}
export interface Webhook {
  id: string;
  name: string;
  description: string;
  url: string;
  enabled: boolean;
  eventTypes: JsonValue;
  secret: string | null;
  lastDelivery: Date | null;
  organizationId: string | null;
  createdAt: Date;
  userId: string | null;
}
export interface UserOrganizationRole {
  userId: string;
  organizationId: string;
  role: Role;
}
export interface Messages {
  id: number;
  content: string;
  createdAt: Date;
  userId: string;
  organizationId: string;
}
export interface LastReadMessage {
  id: number;
  lastMessageId: number;
  userId: string;
  organizationId: string;
}
export interface OrganizationSettings {
  id: number;
  renameNodeGlobally: boolean | null;
  networkConfigRole: Role;
  nodeAddedNotification: boolean | null;
  nodeDeletedNotification: boolean | null;
  nodePermanentlyDeletedNotification: boolean | null;
  userAddedNotification: boolean | null;
  userRemovedNotification: boolean | null;
  permissionChangedNotification: boolean | null;
  networkCreatedNotification: boolean | null;
  networkDeletedNotification: boolean | null;
  emailNotificationsEnabled: boolean | null;
  nodeAddedTemplate: JsonValue | null;
  nodeDeletedTemplate: JsonValue | null;
  nodePermanentlyDeletedTemplate: JsonValue | null;
  userAddedTemplate: JsonValue | null;
  userRemovedTemplate: JsonValue | null;
  permissionChangedTemplate: JsonValue | null;
  networkCreatedTemplate: JsonValue | null;
  networkDeletedTemplate: JsonValue | null;
  organizationId: string;
}
export interface MembershipRequest {
  id: number;
  userId: string;
  organizationId: string;
}
export interface ActivityLog {
  id: number;
  action: string;
  createdAt: Date;
  performedById: string;
  organizationId: string | null;
}
