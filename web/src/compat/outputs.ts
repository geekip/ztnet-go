/** Client-visible response DTOs for the pinned upstream procedures. */
import type * as D from "./dto";
import type { MemberEntity } from "~/types/local/member";
import type { NetworkEntity } from "~/types/local/network";
import type { ProcedureInputs } from "./inputs";
import type { BackupMetadata } from "~/types/backupRestore";

export type UserView = D.User & { currentDeviceId?: string; _count?: { network: number }; networkCount?: number; options?: D.UserOptions; memberOfOrgs?: D.Organization[]; UserDevice?: D.UserDevice[]; userGroup?: D.UserGroup; };
export type MemberView = MemberEntity;
export type NetworkView = D.network & Omit<NetworkEntity, "duplicateRoutes"> & {
  memberCounts?: { authorized: number; total: number; display: string };
  networkMembers?: D.network_members[];
  memberCount?: number;
  duplicateRoutes?: { nwid: string; name: string; duplicatedIPs: string[]; target?: string; via?: string }[];
};
export interface NetworkDetails {
  network: NetworkView;
  memberCount: number;
  authorizedMemberCount: number;
  memberLimit: number | null;
  zombieMembers: MemberView[];
  permanentlyDeletedMembers: MemberView[];
  canChangeNetworkConfig: boolean;
  canRemovePermanentlyDeleted: boolean;
}
export interface MailTemplate { subject: string; body: string }
export type Cursor = { createdAt: Date; id: number } | null;
export interface StatusPage {
  enabled: boolean; events: D.MemberStatusEvent[]; total: number; totalIsCapped: boolean;
  nextCursor: Cursor; pageSize: number; hasEvents?: boolean;
}
export type OrganizationView = D.Organization & {
  networks: NetworkView[]; users: UserView[]; settings?: D.OrganizationSettings; webhooks?: D.Webhook[]; userRoles?: D.UserOrganizationRole[]; invitations: (D.OrganizationInvitation & { tokenUrl?: string })[];
  networkCount?: number; _count?: { networks: number; users: number };
};
export type OrganizationQuota = Pick<D.Organization, "id" | "orgName" | "maxNetworks" | "maxMembersPerNetwork"> & {
  networkCount: number; largestNetworkMembers: number; networksOverMemberCap: number;
  publicNetworks: { nwid: string; name: string }[];
  uncheckedNetworks: { nwid: string; name: string }[];
};
export type ChatMessage = D.Messages & { user: Pick<D.User, "id" | "name" | "email">; isRead?: boolean };
export type LogView = D.ActivityLog & { performedBy?: Pick<D.User, "id" | "name" | "email">; user?: Pick<D.User, "id" | "name" | "email">; organization?: Pick<D.Organization, "id" | "orgName"> };
export interface ControllerStatus {
  address: string; version: string; online: boolean; tcpFallbackActive?: boolean;
  config?: { settings?: { allowManagementFrom?: string[]; allowTcpFallbackRelay?: boolean; listeningOn?: string[] } };
}
export interface ActionResult {
  success?: boolean; error?: boolean | string; message?: string; status?: string; id?: string; nwid?: string; restartRequired?: boolean;
}
export interface OutputOverrides {
  auth: {
    me: UserView;
    getApiToken: D.APIToken[];
    validateResetPasswordToken: { error?: string; email?: string };
    validateEmailVerificationToken: { error?: string; message?: string };
    register: { user: UserView & { memberOfOrgs: D.Organization[] }; message?: string };
    update: UserView;
    addApiToken: D.APIToken;
  };
  org: {
    getAllOrg: OrganizationView[];
    getOrgIdbyUserid: Pick<D.Organization, "id" | "orgName">[];
    getOrgUsers: UserView[];
    getOrgUserRoleById: D.UserOrganizationRole;
    getOrgById: OrganizationView;
    getPlatformUsers: Pick<D.User, "id" | "name" | "email">[];
    getInvites: (D.OrganizationInvitation & { invitation: D.Invitation; hasExpired: boolean; resendable: boolean })[];
    getOrgNotifications: Record<string, { hasUnreadMessages: boolean }>;
    getLogs: LogView[];
    getMessages: ChatMessage[];
    preValidateUserInvite: { organizationId?: string };
    getOrganizationSettings: D.OrganizationSettings;
    getOrganizationNotificationTemplate: MailTemplate;
    getDefaultOrganizationNotificationTemplate: MailTemplate;
    createOrg: OrganizationView;
    createOrgNetwork: NetworkView;
  };
  network: {
    getUserNetworks: NetworkView[];
    getNetworkById: NetworkDetails;
    getNetworkMembers: { members: MemberView[]; totalCount: number; authorizedCount: number };
    getAnotation: D.Notation[];
    getMemberStatusEvents: StatusPage & { members: { id: string; name: string; address: string }[] };
    getFlowRule: string;
    networkName: NetworkView;
    privatePublicNetwork: NetworkView;
    networkDescription: NetworkView;
    createNetwork: ActionResult;
  };
  networkMember: {
    getMemberById: MemberView;
    getMemberNotes: { notes: string; updatedAt: Date | null; canEdit: boolean };
    getMemberAnotations: (D.NetworkMemberNotation & { label: D.Notation })[];
    getNotedMemberIds: { memberIds: string[]; canView: boolean };
    updateMemberNotes: { notes: string; updatedAt: Date | null; canEdit: boolean };
    Update: MemberView;
  };
  settings: {
    getAllOptions: Pick<D.GlobalOptions, "siteName" | "enablePersonalNetworks" | "memberStatusLogEnabled" | "memberStatusLogConnectionChanges">;
    getPublicOptions: Pick<D.GlobalOptions, "siteName">;
    getAdminOptions: { enableRegistration: boolean; oauthExclusiveLogin: boolean; oauthAllowNewUsers: boolean };
  };
  public: {
    getWelcomeMessage: Pick<D.GlobalOptions, "welcomeMessageTitle" | "welcomeMessageBody">;
    registrationAllowed: { enableRegistration: boolean; oauthExclusiveLogin: boolean; oauthAllowNewUsers: boolean };
  };
  mfaAuth: { mfaValidateToken: { error?: string; email?: string } };
  admin: {
    getUsers: (UserView & { _count: { network: number } })[];
    getUser: UserView & { _count: { network: number } };
    getInvitationLink: (D.Invitation & { groupName: string })[];
    getUserGroups: (D.UserGroup & { _count?: { users: number } })[];
    getAllOptions: Omit<D.GlobalOptions, "smtpPassword"> & { smtpPassword: null; hasSmtpPassword: boolean; error?: boolean; message?: string };
    getControllerOptions: { localControllerUrl: string; defaultLocalControllerUrl: string; hasLocalControllerSecret: boolean; urlFromEnv: boolean; secretFromEnv: boolean };
    getControllerStats: { networkCount: number; totalMembers: number; controllerStatus: ControllerStatus; assignedIPs: string[] };
    clearMemberStatusLog: { deleted: number };
    getMemberStatusLogNetworks: Pick<D.network, "nwid" | "name">[];
    getMemberStatusLog: StatusPage & { members: Record<string, { id: string; name: string; nwid: string; networkName: string; organizationId: string | null }[]> };
    getOrganizationQuotas: OrganizationQuota[];
    getMailTemplates: MailTemplate;
    getDefaultMailTemplate: MailTemplate;
    unlinkedNetwork: NetworkView[];
    getPlanet: D.Planet & { rootNodes: D.RootNodes[]; error?: Error };
    getIdentity: { ip: string; identity: string };
    getActivityLogOrganizations: Pick<D.Organization, "id" | "orgName">[];
    getActivityLog: { logs: LogView[]; total: number; nextCursor: Cursor };
    listBackups: { fileName: string; size: number; created: string; modified: string }[];
    createBackup: { fileName: string; success?: boolean; message?: string };
    downloadBackup: { fileName: string; data: string };
    restoreBackup: { restartRequired?: boolean; reauthenticate?: boolean; restoredDatabase?: boolean; requiresConfirmation?: boolean; backupVersion?: string; currentVersion?: string; metadata?: BackupMetadata; success?: boolean; message?: string };
    uploadBackup: { fileName: string; success?: boolean };
  };
}
export type ProcedureOutputs = {
  [R in keyof ProcedureInputs]: {
    [P in keyof ProcedureInputs[R]]: R extends keyof OutputOverrides ? P extends keyof OutputOverrides[R] ? OutputOverrides[R][P] : ActionResult : ActionResult;
  };
};
