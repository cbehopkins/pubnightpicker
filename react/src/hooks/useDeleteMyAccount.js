import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useSelector } from "react-redux";
import { getAuth } from "firebase/auth";
import { reauthenticateGoogleUser, reauthenticatePasswordUser, signOutCurrentUser } from "../firebase";
import { notifyError, notifyInfo } from "../utils/notify";
import { downloadCurrentUserDataExport } from "../utils/userDataExport";
import { requestLastOrders } from "../utils/lastOrdersApi";

/** @typedef {import("../store").RootState} RootState */

const deletionRequestStorageKey = "pubnightpicker.accountDeletionRequestId";
const deletionStatusPollIntervalMs = 3000;

function savedDeletionRequestID(uid) {
    try {
        return globalThis.sessionStorage?.getItem(`${deletionRequestStorageKey}:${uid}`) || "";
    } catch {
        return "";
    }
}

function saveDeletionRequestID(uid, requestID) {
    try {
        const key = `${deletionRequestStorageKey}:${uid}`;
        if (requestID) {
            globalThis.sessionStorage?.setItem(key, requestID);
        } else {
            globalThis.sessionStorage?.removeItem(key);
        }
    } catch {
        // The in-memory request ID still supports this page if storage is unavailable.
    }
}

function waitForNextStatus(signal) {
    return new Promise((resolve) => {
        if (signal.aborted) {
            resolve();
            return;
        }
        const finish = () => {
            clearTimeout(timer);
            signal.removeEventListener("abort", finish);
            resolve();
        };
        const timer = setTimeout(finish, deletionStatusPollIntervalMs);
        signal.addEventListener("abort", finish, { once: true });
    });
}

function useDeleteMyAccount() {
    const navigate = useNavigate();
    const uid = useSelector(/** @param {RootState} state */(state) => state.auth.uid);
    const email = useSelector(/** @param {RootState} state */(state) => state.auth.email);
    const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
    const [showTypedConfirm, setShowTypedConfirm] = useState(false);
    const [showReauth, setShowReauth] = useState(false);
    const [isDeleting, setIsDeleting] = useState(false);
    const [isExporting, setIsExporting] = useState(false);
    const [errorString, setErrorString] = useState("");
    const [deleteProgress, setDeleteProgress] = useState("");
    const [requestID, setRequestID] = useState(() => savedDeletionRequestID(uid));

    const auth = getAuth();
    const providerIds = auth.currentUser?.providerData?.map((provider) => provider.providerId) || [];
    const reauthenticationProvider = providerIds.includes("password")
        ? "password"
        : providerIds.includes("google.com")
            ? "google.com"
            : null;
    const confirmLabel = email || uid || "your account identifier";
    const expectedConfirmation = String(confirmLabel).trim().toLowerCase();

    useEffect(() => {
        if (!uid || !requestID) {
            return undefined;
        }
        const controller = new AbortController();
        setIsDeleting(true);
        setDeleteProgress("Deletion request accepted. Waiting for cleanup...");

        const observeRequest = async () => {
            while (!controller.signal.aborted) {
                let status;
                try {
                    status = await requestLastOrders(`api/deletion-requests/${encodeURIComponent(requestID)}`, {
                        method: "GET",
                        signal: controller.signal,
                    });
                } catch (error) {
                    if (controller.signal.aborted) {
                        return;
                    }
                    if (error?.status >= 500 || ["connection_error", "backend_error"].includes(error?.code)) {
                        setDeleteProgress("Deletion is still pending. Status is temporarily unavailable; retrying...");
                        await waitForNextStatus(controller.signal);
                        continue;
                    }
                    setIsDeleting(false);
                    setDeleteProgress("");
                    setErrorString("The deletion request was accepted, but its outcome could not be confirmed. Contact an administrator.");
                    return;
                }

                if (status?.status === "auth_deleted") {
                    const signOutResult = await signOutCurrentUser();
                    if (!signOutResult.ok) {
                        setIsDeleting(false);
                        setDeleteProgress("");
                        setErrorString(signOutResult.message || "The account was deleted, but this browser could not clear its sign-in session.");
                        return;
                    }
                    saveDeletionRequestID(uid, "");
                    setRequestID("");
                    setIsDeleting(false);
                    setDeleteProgress("");
                    notifyInfo("Your account and app data were deleted.");
                    navigate("/");
                    return;
                }
                if (status?.status === "pending" || status?.status === "dry_run_validated") {
                    setDeleteProgress(status.status === "pending"
                        ? "Deletion is pending. Your account has not yet been deleted."
                        : "Deletion is queued but not yet complete.");
                    await waitForNextStatus(controller.signal);
                    continue;
                }

                setIsDeleting(false);
                setDeleteProgress("");
                setErrorString(`Deletion was not confirmed (status: ${status?.status || "unknown"}). Contact an administrator.`);
                return;
            }
        };

        void observeRequest();
        return () => controller.abort();
    }, [navigate, requestID, uid]);

    const runSelfDelete = useCallback(async () => {
        if (!uid) {
            setErrorString("No active user session found");
            return;
        }

        setIsDeleting(true);
        setDeleteProgress("Submitting deletion request...");
        try {
            const response = await requestLastOrders("api/deletion-requests", {
                method: "POST",
                body: { target_uid: uid },
            });
            if (!response?.request_id || response.status !== "pending") {
                throw new Error("Last Orders returned an invalid deletion request response.");
            }
            saveDeletionRequestID(uid, response.request_id);
            setRequestID(response.request_id);
            setDeleteProgress("Deletion request accepted. Waiting for cleanup...");
        } catch (error) {
            console.error(error);
            setIsDeleting(false);
            setDeleteProgress("");
            setErrorString(error?.code === "connection_error"
                ? "The submission could not be confirmed. Retrying may create a duplicate request; contact an administrator if the status is unclear."
                : error?.message || "Could not submit the account deletion request.");
        }
    }, [uid]);

    const exportMyData = useCallback(async () => {
        if (!uid) {
            return;
        }

        setIsExporting(true);
        try {
            await downloadCurrentUserDataExport(uid);
        } catch (error) {
            console.error(error);
            notifyError(error?.message || "Unable to export your data.");
        } finally {
            setIsExporting(false);
        }
    }, [uid]);

    const requestDelete = useCallback(() => {
        setShowDeleteConfirm(true);
    }, []);

    const cancelDelete = useCallback(() => {
        setShowDeleteConfirm(false);
    }, []);

    const confirmDeleteStepOne = useCallback(() => {
        setShowDeleteConfirm(false);
        setShowTypedConfirm(true);
    }, []);

    const cancelTypedConfirm = useCallback(() => {
        setShowTypedConfirm(false);
    }, []);

    const typedConfirmHandler = useCallback(async (event, ref) => {
        event.preventDefault();
        const enteredValue = String(ref.current.value || "").trim().toLowerCase();

        if (!enteredValue || enteredValue !== expectedConfirmation) {
            setErrorString(`Type ${confirmLabel} exactly to continue.`);
            return;
        }

        setShowTypedConfirm(false);
        if (reauthenticationProvider === "password") {
            setShowReauth(true);
            return;
        }
        if (reauthenticationProvider === "google.com") {
            const reauthResult = await reauthenticateGoogleUser();
            if (!reauthResult.ok) {
                setErrorString(reauthResult.message || "Could not verify your Google account.");
                return;
            }
            await runSelfDelete();
            return;
        }
        setErrorString("This account cannot be reauthenticated for deletion. Please sign in with a supported provider.");
    }, [confirmLabel, expectedConfirmation, reauthenticationProvider, runSelfDelete]);

    const reauthenticateAndDelete = useCallback(async (event, ref) => {
        event.preventDefault();
        const passwordValue = String(ref.current.value || "");

        const reauthResult = await reauthenticatePasswordUser(passwordValue);
        if (!reauthResult.ok) {
            setErrorString(reauthResult.message || "Could not verify your password");
            return;
        }

        setShowReauth(false);
        await runSelfDelete();
    }, [runSelfDelete]);

    const cancelReauth = useCallback(() => {
        setShowReauth(false);
    }, []);

    const clearError = useCallback(() => {
        setErrorString("");
    }, []);

    return {
        confirmLabel,
        showDeleteConfirm,
        showTypedConfirm,
        showReauth,
        isDeleting,
        isExporting,
        errorString,
        deleteProgress,
        requestDelete,
        cancelDelete,
        confirmDeleteStepOne,
        cancelTypedConfirm,
        typedConfirmHandler,
        reauthenticateAndDelete,
        cancelReauth,
        exportMyData,
        clearError,
    };
}

export default useDeleteMyAccount;
