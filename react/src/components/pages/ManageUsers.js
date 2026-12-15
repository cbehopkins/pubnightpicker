import { useCallback, useEffect, useMemo, useState } from "react";
import { NavLink, useParams } from "react-router-dom";
import { useSelector } from "react-redux";
import { Alert, Form, Table } from "react-bootstrap";
import { useAllRoles } from "../../hooks/useRoles";
import { useIsMobileView } from "../../hooks/useIsMobileView";
import ProtectedRoute from "../ProtectedRoute";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import Modal from "../UI/Modal";
import Button from "../UI/Button";
import ConfirmModal from "../UI/ConfirmModal";
import TextModal from "../UI/TextModal";
import {
    CONSOLIDATED_PERMISSION_COLUMNS,
} from "../../permissions";
import { notifyError, notifyInfo } from "../../utils/notify";

const MANAGE_USERS_NARROW_BREAKPOINT = 1200;
const deletionStatusPollIntervalMs = 3000;
const adminDeletionRequestStorageKey = "pubnightpicker.adminDeletionRequestId";

function savedAdminDeletionRequestID(requesterUID, targetUID) {
    if (!requesterUID || !targetUID) {
        return "";
    }
    try {
        return globalThis.sessionStorage?.getItem(
            `${adminDeletionRequestStorageKey}:${encodeURIComponent(requesterUID)}:${encodeURIComponent(targetUID)}`
        ) || "";
    } catch {
        return "";
    }
}

function saveAdminDeletionRequestID(requesterUID, targetUID, requestID) {
    if (!requesterUID || !targetUID || !requestID) {
        return;
    }
    try {
        globalThis.sessionStorage?.setItem(
            `${adminDeletionRequestStorageKey}:${encodeURIComponent(requesterUID)}:${encodeURIComponent(targetUID)}`,
            requestID
        );
    } catch {
        // The in-memory request ID still supports this page if storage is unavailable.
    }
}

function isDeletionRequestPending(status) {
    return status === "pending" || status === "dry_run_validated";
}

function deletionStatusMessage(status) {
    if (status === "pending") {
        return "Deletion is pending (queued or being processed). Deletion is not confirmed complete.";
    }
    if (status === "dry_run_validated") {
        return "Dry run validated; deletion was not performed. The request remains pending.";
    }
    if (status === "auth_deleted") {
        return "Deletion completed.";
    }
    return `Deletion failed with status ${status || "unknown"}. Deletion was not confirmed.`;
}

function DeletionRequestStatusAlert({ requestID, status, statusError }) {
    if (!requestID) {
        return null;
    }
    const pending = isDeletionRequestPending(status);
    const complete = status === "auth_deleted";

    return (
        <Alert variant={complete ? "success" : pending ? "warning" : "danger"} className="mb-3 py-2">
            <div>{deletionStatusMessage(status)}</div>
            <div className="small">Request ID: {requestID}</div>
            {statusError && <div className="small">{statusError}</div>}
        </Alert>
    );
}

function userHasRole(roles, roleName, uid) {
    if (!roles || !uid) {
        return false;
    }
    const roleDict = roles[roleName];
    return roleDict?.[uid] === true;
}

function UIDModal({ uid, onClose }) {
    return (
        <div className="bg-body text-body rounded shadow p-4 border" style={{ minWidth: "350px" }}>
            <h3 className="h5 mb-3">User ID</h3>
            <p className="mb-3 font-monospace border rounded bg-body-tertiary p-3 text-break">{uid}</p>
            <div className="d-flex gap-2 justify-content-end">
                <Button
                    type="button"
                    variant="success"
                    onClick={() => {
                        navigator.clipboard.writeText(uid);
                        onClose();
                    }}
                >
                    Copy and Close
                </Button>
                <Button type="button" variant="secondary" onClick={onClose}>
                    Close
                </Button>
            </div>
        </div>
    );
}

function useManageUsersState() {
    const [mergedUsers, setMergedUsers] = useState({});

    useEffect(() => {
        let active = true;
        void requestLastOrders("/api/admin/users", { method: "GET" })
            .then((payload) => {
                if (!active || !Array.isArray(payload?.users)) {
                    return;
                }
                const nextUsers = {};
                payload.users.forEach((user) => {
                    if (typeof user?.uid !== "string" || user.uid.length === 0) {
                        return;
                    }
                    nextUsers[user.uid] = { ...user, uid: user.uid };
                });
                setMergedUsers(nextUsers);
            })
            .catch((error) => {
                if (active) {
                    console.error("Error loading users for admin view", error);
                    setMergedUsers({});
                }
            });
        return () => {
            active = false;
        };
    }, []);

    const sortedUsers = useMemo(() => {
        return Object.entries(mergedUsers).sort(([, a], [, b]) => {
            const nameA = (a?.name || a?.email || "").trim();
            const nameB = (b?.name || b?.email || "").trim();
            return nameA.localeCompare(nameB, undefined, { sensitivity: "base" });
        });
    }, [mergedUsers]);

    const {
        roles,
        loading: roleGrantsLoading,
        errorMessage: roleGrantsError,
        retry: retryRoleGrants,
        setRoleGrant,
    } = useAllRoles();

    const isAdmin = useCallback((uid) => userHasRole(roles, "admin", uid), [roles]);
    const hasRole = useCallback((uid, roleName) => userHasRole(roles, roleName, uid), [roles]);

    const handleAdminClick = useCallback(async (uid, value) => {
        const currentlyAdmin = isAdmin(uid);
        if (currentlyAdmin === value) {
            return;
        }
        try {
            await setRoleGrant("admin", uid, value);
        } catch (error) {
            notifyError(error?.message || "Unable to update administrator grant.");
        }
    }, [isAdmin, setRoleGrant]);

    const handleRoleClick = useCallback(async (uid, roleName, value) => {
        const currentlyHasRole = hasRole(uid, roleName);
        if (currentlyHasRole === value) {
            return;
        }
        try {
            await setRoleGrant(roleName, uid, value);
        } catch (error) {
            notifyError(error?.message || "Unable to update role grant.");
        }
    }, [hasRole, setRoleGrant]);

    return {
        users: mergedUsers,
        sortedUsers,
        isAdmin,
        hasRole,
        handleAdminClick,
        handleRoleClick,
        roleGrantsLoading,
        roleGrantsError,
        retryRoleGrants,
    };
}

function UserPermissionsChecklist({
    uid,
    isAdmin,
    hasRole,
    handleAdminClick,
    handleRoleClick,
    disabled,
}) {
    const userIsAdmin = isAdmin(uid);

    return (
        <div className="d-flex flex-column gap-2">
            <Form.Check
                type="checkbox"
                id={`admin-${uid}`}
                name="admin"
                label="Admin"
                checked={userIsAdmin}
                disabled={disabled}
                onChange={(event) => {
                    handleAdminClick(uid, event.target.checked);
                }}
            />
            {CONSOLIDATED_PERMISSION_COLUMNS.map((column) => (
                <Form.Check
                    key={column.key}
                    type="checkbox"
                    id={`${column.key}-${uid}`}
                    name={column.key}
                    label={column.label}
                    checked={hasRole(uid, column.key)}
                    disabled={disabled}
                    onChange={(event) => {
                        handleRoleClick(uid, column.key, event.target.checked);
                    }}
                />
            ))}
        </div>
    );
}

function ManageUsersList({ sortedUsers }) {
    return (
        <div className="list-group">
            {sortedUsers.map(([uid, value]) => {
                const displayName = value?.name || value?.email || uid;
                return (
                    <NavLink
                        key={uid}
                        to={`/admin/users/${uid}`}
                        className="list-group-item list-group-item-action d-flex flex-column"
                    >
                        <span className="fw-semibold">{displayName}</span>
                        <span className="small text-body-secondary text-break">{value?.email || "No email"}</span>
                    </NavLink>
                );
            })}
        </div>
    );
}

import PreferencesForm from "./PreferencesForm";

function ManageUsersTable({
    sortedUsers,
    isAdmin,
    hasRole,
    handleAdminClick,
    handleRoleClick,
    onViewUid,
    disabled,
}) {
    const [editingUser, setEditingUser] = useState(null);
    return (
        <>
            <div>
                <Table striped bordered hover size="sm" className="align-middle bg-body">
                    <thead>
                        <tr>
                            <th className="sticky-top bg-body"></th>
                            <th className="sticky-top bg-body">Name</th>
                            <th className="sticky-top bg-body">Email</th>
                            <th className="sticky-top bg-body">Admin</th>
                            {CONSOLIDATED_PERMISSION_COLUMNS.map((column) => (
                                <th key={column.key} className="sticky-top bg-body">{column.label}</th>
                            ))}
                            <th className="sticky-top bg-body">Edit</th>
                        </tr>
                    </thead>
                    <tbody>
                        {sortedUsers.map(([key, value]) => {
                            const userPermissions = CONSOLIDATED_PERMISSION_COLUMNS.reduce((acc, column) => {
                                acc[column.key] = hasRole(key, column.key);
                                return acc;
                            }, {});

                            return (
                                <tr key={key}>
                                    <td>
                                        <Button
                                            type="button"
                                            variant="info"
                                            size="sm"
                                            onClick={() => onViewUid(key)}
                                        >
                                            View UID
                                        </Button>
                                    </td>
                                    <td>
                                        <NavLink to={`/admin/users/${key}`} className="link-primary">
                                            {value?.name || value?.email || key}
                                        </NavLink>
                                    </td>
                                    <td>{value?.email || "No email"}</td>
                                    <td>
                                        <Form.Check
                                            type="checkbox"
                                            name="admin"
                                            checked={isAdmin(key)}
                                            disabled={disabled}
                                            onChange={(event) => {
                                                handleAdminClick(key, event.target.checked);
                                            }}
                                        />
                                    </td>
                                    {CONSOLIDATED_PERMISSION_COLUMNS.map((column) => (
                                        <td key={column.key}>
                                            <Form.Check
                                                type="checkbox"
                                                name={column.key}
                                                checked={userPermissions[column.key]}
                                                disabled={disabled}
                                                onChange={(event) => {
                                                    handleRoleClick(key, column.key, event.target.checked);
                                                }}
                                            />
                                        </td>
                                    ))}
                                    <td>
                                        <Button
                                            type="button"
                                            variant="primary"
                                            size="sm"
                                            onClick={() => setEditingUser({ uid: key, label: value?.name || value?.email || key })}
                                        >
                                            Edit Preferences
                                        </Button>
                                    </td>
                                </tr>
                            );
                        })}
                    </tbody>
                </Table>
            </div>
            {editingUser && (
                <Modal onBackdropClick={() => setEditingUser(null)}>
                    <div className="p-2">
                        <h3 className="h5 mb-3">Edit Preferences for {editingUser.label}</h3>
                        <PreferencesForm
                            method="post"
                            uid={editingUser.uid}
                            isAdminEditing={true}
                            onCancel={() => setEditingUser(null)}
                        />
                    </div>
                </Modal>
            )}
        </>
    );
}

function ManageUsers() {
    const [selectedUID, setSelectedUID] = useState(null);
    const isMobileView = useIsMobileView(MANAGE_USERS_NARROW_BREAKPOINT);
    const {
        sortedUsers,
        isAdmin,
        hasRole,
        handleAdminClick,
        handleRoleClick,
        roleGrantsLoading,
        roleGrantsError,
        retryRoleGrants,
    } = useManageUsersState();

    return (
        <div className="py-3 text-body">
            <h1 className="h3 mb-4">Manage Users</h1>

            <p className="small text-body-secondary">
                These are explicit global grants. Global administrators inherit all permissions; inherited permissions are not shown as grants.
            </p>
            {roleGrantsLoading && <p role="status">Loading explicit role grants...</p>}
            {roleGrantsError && (
                <Alert variant="danger" role="alert">
                    {roleGrantsError} <Button type="button" variant="secondary" size="sm" onClick={retryRoleGrants}>Retry</Button>
                </Alert>
            )}

            {sortedUsers.length === 0 ? (
                <p className="text-muted">No users to display.</p>
            ) : isMobileView ? (
                <ManageUsersList sortedUsers={sortedUsers} />
            ) : (
                <ManageUsersTable
                    sortedUsers={sortedUsers}
                    isAdmin={isAdmin}
                    hasRole={hasRole}
                    handleAdminClick={handleAdminClick}
                    handleRoleClick={handleRoleClick}
                    onViewUid={setSelectedUID}
                    disabled={roleGrantsLoading || Boolean(roleGrantsError)}
                />
            )}

            {selectedUID && (
                <Modal>
                    <UIDModal uid={selectedUID} onClose={() => setSelectedUID(null)} />
                </Modal>
            )}
        </div>
    );
}

function ManageUserDetailPage() {
    const { userId } = useParams();
    const currentUid = useSelector((state) => state.auth.uid);
    const [selectedUID, setSelectedUID] = useState(null);
    const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
    const [showDeleteTypedConfirm, setShowDeleteTypedConfirm] = useState(false);
    const [isDeletingUser, setIsDeletingUser] = useState(false);
    const [deleteError, setDeleteError] = useState("");
    const [deleteProgress, setDeleteProgress] = useState("");
    const [deletionRequestID, setDeletionRequestID] = useState(() => savedAdminDeletionRequestID(currentUid, userId));
    const [deletionRequestStatus, setDeletionRequestStatus] = useState(null);
    const [deletionStatusError, setDeletionStatusError] = useState("");
    const [editingPrefs, setEditingPrefs] = useState(false);
    const {
        users,
        handleAdminClick,
        handleRoleClick,
        isAdmin,
        hasRole,
        roleGrantsLoading,
        roleGrantsError,
        retryRoleGrants,
    } = useManageUsersState();

    const user = users[userId];
    const hasLoadedUsers = Object.keys(users).length > 0;
    const deletingSelf = Boolean(userId && currentUid && userId === currentUid);
    const deletionStatus = deletionRequestStatus?.status;
    const deletionPending = isDeletionRequestPending(deletionStatus);
    const deletionComplete = deletionStatus === "auth_deleted";

    useEffect(() => {
        if (!deletionRequestID) {
            return undefined;
        }

        const controller = new AbortController();
        let retryTimeout;
        const readStatus = async () => {
            try {
                const status = await requestLastOrders(
                    `/api/deletion-requests/${encodeURIComponent(deletionRequestID)}`,
                    { method: "GET", signal: controller.signal }
                );
                if (controller.signal.aborted) {
                    return;
                }
                setDeletionRequestStatus(status);
                setDeletionStatusError("");
                if (isDeletionRequestPending(status?.status)) {
                    retryTimeout = setTimeout(readStatus, deletionStatusPollIntervalMs);
                }
            } catch (error) {
                if (controller.signal.aborted) {
                    return;
                }
                if (error?.status >= 500 || ["connection_error", "backend_error"].includes(error?.code)) {
                    setDeletionStatusError("Status is temporarily unavailable; retrying...");
                    retryTimeout = setTimeout(readStatus, deletionStatusPollIntervalMs);
                    return;
                }
                setDeletionStatusError("Unable to read the deletion request status.");
            }
        };

        void readStatus();
        return () => {
            controller.abort();
            clearTimeout(retryTimeout);
        };
    }, [deletionRequestID]);

    if (!user && !hasLoadedUsers) {
        return (
            <div className="py-3 text-body">
                <h1 className="h3 mb-4">Manage User</h1>
                <p>Loading user details...</p>
            </div>
        );
    }

    if (!user) {
        return (
            <div className="py-3 text-body">
                <h1 className="h3 mb-4">Manage User</h1>
                <p className="mb-3">User not found.</p>
                <DeletionRequestStatusAlert
                    requestID={deletionRequestID}
                    status={deletionStatus}
                    statusError={deletionStatusError}
                />
                <NavLink to="/admin/users" className="btn btn-secondary">Back to Manage Users</NavLink>
            </div>
        );
    }

    return (
        <div className="py-3 text-body">
            <div className="d-flex flex-wrap gap-2 align-items-center mb-3">
                <NavLink to="/admin/users" className="btn btn-secondary">Back to Manage Users</NavLink>
                <Button type="button" variant="info" onClick={() => setSelectedUID(userId)}>View UID</Button>
                <Button
                    type="button"
                    variant="primary"
                    onClick={() => setEditingPrefs(true)}
                >
                    Edit Preferences
                </Button>
                <Button
                    type="button"
                    variant="danger"
                    disabled={deletingSelf || isDeletingUser || deletionPending || deletionComplete}
                    onClick={() => setShowDeleteConfirm(true)}
                >
                    {isDeletingUser
                        ? "Submitting deletion request..."
                        : deletionPending
                            ? "Deletion pending"
                            : deletionComplete
                                ? "Deletion confirmed"
                                : "Delete User"}
                </Button>
            </div>

            {deletingSelf && (
                <p className="text-warning mb-3">
                    You cannot delete your own account from Manage Users. Use My Preferences instead.
                </p>
            )}

            {isDeletingUser && deleteProgress && (
                <Alert variant="warning" className="mb-3 py-2">
                    {deleteProgress}
                </Alert>
            )}

            <DeletionRequestStatusAlert
                requestID={deletionRequestID}
                status={deletionStatus}
                statusError={deletionStatusError}
            />

            <h1 className="h3 mb-1">Manage User</h1>
            <h2 className="h4 mb-1">{user?.name || user?.email || userId}</h2>
            <p className="text-body-secondary mb-3 text-break">{user?.email || "No email"}</p>

            <p className="small text-body-secondary">
                These are explicit global grants. Global administrators inherit all permissions; inherited permissions are not shown as grants.
            </p>
            {roleGrantsLoading && <p role="status">Loading explicit role grants...</p>}
            {roleGrantsError && (
                <Alert variant="danger" role="alert">
                    {roleGrantsError} <Button type="button" variant="secondary" size="sm" onClick={retryRoleGrants}>Retry</Button>
                </Alert>
            )}

            <UserPermissionsChecklist
                uid={userId}
                isAdmin={isAdmin}
                hasRole={hasRole}
                handleAdminClick={handleAdminClick}
                handleRoleClick={handleRoleClick}
                disabled={roleGrantsLoading || Boolean(roleGrantsError)}
            />

            {selectedUID && (
                <Modal>
                    <UIDModal uid={selectedUID} onClose={() => setSelectedUID(null)} />
                </Modal>
            )}

            {editingPrefs && (
                <Modal onBackdropClick={() => setEditingPrefs(false)}>
                    <div className="p-2">
                        <h3 className="h5 mb-3">Edit Preferences for {user?.name || user?.email || userId}</h3>
                        <PreferencesForm
                            method="post"
                            uid={userId}
                            isAdminEditing={true}
                            onCancel={() => setEditingPrefs(false)}
                        />
                    </div>
                </Modal>
            )}

            {showDeleteConfirm && (
                <ConfirmModal
                    title="Delete this user?"
                    detail="This queues a backend request to delete this user's app data and account."
                    confirm_text="Continue"
                    cancel_text="Cancel"
                    on_confirm={() => {
                        setShowDeleteConfirm(false);
                        setShowDeleteTypedConfirm(true);
                    }}
                    on_cancel={() => setShowDeleteConfirm(false)}
                />
            )}

            {showDeleteTypedConfirm && (
                <TextModal
                    title="Type to confirm deletion"
                    detail={`Type ${user?.email || userId} to confirm.`}
                    name="admin_delete_user_confirm"
                    confirm_text="Delete User"
                    cancel_text="Cancel"
                    on_confirm={async (event, ref) => {
                        event.preventDefault();
                        const expectedValue = String(user?.email || userId || "").trim().toLowerCase();
                        const typedValue = String(ref.current.value || "").trim().toLowerCase();
                        if (!expectedValue || typedValue !== expectedValue) {
                            setDeleteError(`Type ${user?.email || userId} exactly to continue.`);
                            return;
                        }
                        if (currentUid === userId) {
                            notifyError("You cannot delete your own account from Manage Users.");
                            return;
                        }

                        setShowDeleteTypedConfirm(false);
                        setIsDeletingUser(true);
                        setDeleteProgress("Queueing deletion request...");
                        try {
                            const response = await requestLastOrders("/api/deletion-requests", {
                                method: "POST",
                                body: { target_uid: userId },
                            });
                            if (!response?.request_id || response.status !== "pending") {
                                throw new Error("Last Orders returned an invalid deletion request response.");
                            }
                            saveAdminDeletionRequestID(currentUid, userId, response.request_id);
                            setDeletionRequestID(response.request_id);
                            setDeletionRequestStatus({ status: "pending" });
                            notifyInfo(`Deletion request accepted (pending). Request ID: ${response.request_id}`);
                        } catch (error) {
                            console.error(error);
                            notifyError(error?.code === "connection_error"
                                ? "The deletion request could not be confirmed. Retrying may create a duplicate; contact an administrator to check its status."
                                : error?.message || "Unable to delete this user.");
                        } finally {
                            setIsDeletingUser(false);
                            setDeleteProgress("");
                        }
                    }}
                    on_cancel={() => setShowDeleteTypedConfirm(false)}
                />
            )}

            {deleteError && (
                <ConfirmModal
                    title="Delete user error"
                    detail={deleteError}
                    confirm_text="Ok"
                    confirm_only={true}
                    on_confirm={() => setDeleteError("")}
                />
            )}
        </div>
    );
}

export const ManageUserDetail = ProtectedRoute(ManageUserDetailPage, "admin", "/");
export default ProtectedRoute(ManageUsers, "admin", "/");
