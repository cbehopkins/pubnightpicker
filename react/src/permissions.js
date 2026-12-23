import { store } from "./store";

/** @typedef {Record<string, boolean>} RoleUserMap */
/** @typedef {true | false | RoleUserMap | null | undefined} RoleValue */
/** @typedef {Record<string, RoleValue>} RolesMap */

export const PERMISSIONS = {
    canChat: "canChat",
    canVote: "canVote",
    canAddPubToPoll: "canAddPubToPoll",
    canCreatePoll: "canCreatePoll",
    canCompletePoll: "canCompletePoll",
    canManagePubs: "canManagePubs",
    canEditLocations: "canEditLocations",
    canShowVoters: "canShowVoters",
    canDeleteAnyMessage: "canDeleteAnyMessage",
}

export const CONSOLIDATED_PERMISSION_COLUMNS = [
    { key: PERMISSIONS.canChat, label: "Can Chat" },
    { key: PERMISSIONS.canVote, label: "Can Vote" },
    { key: PERMISSIONS.canAddPubToPoll, label: "Can Add/Delete Poll Pubs" },
    { key: PERMISSIONS.canCreatePoll, label: "Can Create/Delete Poll" },
    { key: PERMISSIONS.canCompletePoll, label: "Can Complete/Reschedule" },
    { key: PERMISSIONS.canManagePubs, label: "Can Manage Venues" },
    { key: PERMISSIONS.canEditLocations, label: "Can Edit Locations" },
    { key: PERMISSIONS.canShowVoters, label: "Can Show Voters" },
    { key: PERMISSIONS.canDeleteAnyMessage, label: "Can Delete Any Message" },
]

export const ADMIN_DEFAULT_PERMISSIONS = [
    PERMISSIONS.canChat,
    PERMISSIONS.canVote,
    PERMISSIONS.canAddPubToPoll,
    PERMISSIONS.canCreatePoll,
    PERMISSIONS.canCompletePoll,
    PERMISSIONS.canManagePubs,
    PERMISSIONS.canEditLocations,
    PERMISSIONS.canShowVoters,
    PERMISSIONS.canDeleteAnyMessage,
]

/**
 * @param {RolesMap | null | undefined} roles
 * @param {string} roleName
 * @param {string | null | undefined} uid
 * @returns {boolean}
 */
export function hasPermissionInRoles(roles, roleName, uid) {
    if (!roles || !uid) {
        return false;
    }

    if (roleName !== "admin") {
        const adminValue = roles.admin;
        if (adminValue === true) {
            return true;
        }
        if (adminValue && typeof adminValue === "object" && adminValue[uid] === true) {
            return true;
        }
    }

    const roleValue = roles[roleName];
    if (roleValue === true) {
        return true;
    }

    if (roleValue && typeof roleValue === "object") {
        return roleValue[uid] === true;
    }

    return false;
}

export function hasCurrentUserPermission(roleName) {
    const state = store.getState();
    const typedState = /** @type {{ auth?: { roles?: RolesMap, rolesStatus?: string, uid?: string | null } }} */ (state);
    if (typedState.auth?.rolesStatus !== "ready") {
        return false;
    }
    return hasPermissionInRoles(typedState.auth?.roles, roleName, typedState.auth?.uid);
}

export class PermissionError extends Error {
    /**
     * @param {string} roleName
     * @param {string} actionDescription
     */
    constructor(roleName, actionDescription) {
        super(`Permission denied for ${actionDescription}. Missing role: ${roleName}`);
        this.name = "PermissionError";
        this.roleName = roleName;
        this.actionDescription = actionDescription;
    }
}

export function assertCurrentUserPermission(roleName, actionDescription) {
    if (hasCurrentUserPermission(roleName)) {
        return;
    }

    throw new PermissionError(roleName, actionDescription);
}

export function getUserFacingErrorMessage(error, fallbackMessage = "Something went wrong. Please try again.") {
    if (error instanceof PermissionError) {
        return `You do not have permission for ${error.actionDescription}.`;
    }

    if (error instanceof Error && error.message) {
        return error.message;
    }

    return fallbackMessage;
}
