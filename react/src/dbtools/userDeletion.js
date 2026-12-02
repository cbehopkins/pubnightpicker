import {
    collection,
    deleteDoc,
    doc,
    getDocs,
} from "firebase/firestore";
import { db } from "../firebase";
import { requestLastOrders } from "../utils/lastOrdersApi";

/**
 * @typedef {Object} DeletionSummary
 * @property {number} votesDocsUpdated
 * @property {boolean} votesBackendPending
 * @property {number} attendanceDocsUpdated
 * @property {boolean} attendanceBackendPending
 * @property {number} messagesAnonymized
 * @property {number} pushEndpointsDeleted
 * @property {number} roleDocsUpdated
 * @property {number} profileDocsDeleted
 */

/**
 * @param {{
 *  votes?: { updatedDocs?: number, backendPending?: boolean },
 *  attendance?: { updatedDocs?: number, backendPending?: boolean },
 *  messages?: { updatedDocs?: number },
 *  pushEndpoints?: { deletedDocs?: number },
 *  roles?: { updatedRoleDocs?: number },
 *  profiles?: { deleted?: boolean },
 * }} result
 * @returns {DeletionSummary}
 */
export function summarizeDeletionResult(result) {
    return {
        votesDocsUpdated: Number(result?.votes?.updatedDocs || 0),
        votesBackendPending: result?.votes?.backendPending === true,
        attendanceDocsUpdated: Number(result?.attendance?.updatedDocs || 0),
        attendanceBackendPending: result?.attendance?.backendPending === true,
        messagesAnonymized: Number(result?.messages?.updatedDocs || 0),
        pushEndpointsDeleted: Number(result?.pushEndpoints?.deletedDocs || 0),
        roleDocsUpdated: Number(result?.roles?.updatedRoleDocs || 0),
        profileDocsDeleted: result?.profiles?.deleted ? 2 : 0,
    };
}

/**
 * @param {DeletionSummary} summary
 */
export function deletionSummaryLines(summary) {
    return [
        summary.votesBackendPending
            ? "Votes cleanup: queued for trusted backend"
            : `Votes docs updated: ${summary.votesDocsUpdated}`,
        summary.attendanceBackendPending
            ? "Attendance cleanup: queued for trusted backend"
            : `Attendance docs updated: ${summary.attendanceDocsUpdated}`,
        `Messages anonymized: ${summary.messagesAnonymized}`,
        `Push endpoints deleted: ${summary.pushEndpointsDeleted}`,
        `Role docs updated: ${summary.roleDocsUpdated}`,
        `Profile docs deleted: ${summary.profileDocsDeleted}`,
    ];
}

/**
 * @param {string} targetUid
 */
export async function deleteUserPushEndpoints(targetUid) {
    const pushSnapshot = await getDocs(collection(db, "users", targetUid, "push_endpoints"));
    let deletedDocs = 0;

    for (const endpointDoc of pushSnapshot.docs) {
        await deleteDoc(endpointDoc.ref);
        deletedDocs += 1;
    }

    return { deletedDocs };
}

/**
 * @param {string} targetUid
 */
export async function deleteUserProfileDocs(targetUid) {
    await Promise.all([
        deleteDoc(doc(db, "users", targetUid)),
        deleteDoc(doc(db, "user-public", targetUid)),
    ]);

    return { deleted: true };
}

/**
 * @param {string} targetUid
 */
export async function deleteUserAppData(targetUid) {
    const [votesResult, attendanceResult, messages, pushEndpoints] = await Promise.all([
        requestLastOrders("api/account/votes/cleanup", { method: "POST" }),
        requestLastOrders("api/account/attendance/cleanup", { method: "POST" }),
        requestLastOrders("api/account/messages/cleanup", { method: "POST" }).then((result) => ({
            updatedDocs: Number(result?.updatedDocuments || 0),
        })),
        deleteUserPushEndpoints(targetUid),
    ]);

    const votes = {
        updatedDocs: Number(votesResult?.updatedDocuments || 0),
        backendPending: votesResult?.backendPending === true,
    };
    const attendance = {
        updatedDocs: Number(attendanceResult?.updatedDocuments || 0),
        backendPending: attendanceResult?.backendPending === true,
    };

    const roles = { updatedRoleDocs: 0 };
    const profiles = await deleteUserProfileDocs(targetUid);

    return {
        votes,
        attendance,
        messages,
        pushEndpoints,
        roles,
        profiles,
    };
}
