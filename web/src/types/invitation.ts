import { Invitation } from "~/compat/dto";

export type InvitationLinkType = Invitation & { groupName: string | null };
