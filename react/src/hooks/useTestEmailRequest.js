import { useCallback, useEffect, useRef, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";

export function testEmailStorageKey(uid) {
    return `pubnightpicker:test-email-request:${uid}`;
}

const TERMINAL_STATUSES = new Set([
    "accepted",
    "suppressed",
    "missing_address",
    "rate_limited",
    "refused",
    "failed",
    "unknown",
]);

/**
 * @param {string | null | undefined} uid
 * @param {number} timeoutMs
 */
export default function useTestEmailRequest(uid, timeoutMs = 60000) {
    const [status, setStatus] = useState("idle");
    const [address, setAddress] = useState(null);
    const requestIdRef = useRef(null);
    const timeoutRef = useRef(null);

    const clearTimeoutRef = useCallback(() => {
        if (timeoutRef.current !== null) {
            clearTimeout(timeoutRef.current);
            timeoutRef.current = null;
        }
    }, []);

    const lookup = useCallback(async (requestId) => {
        if (!uid) {
            return;
        }
        try {
            const data = await requestLastOrders(`api/diagnostics/email/${requestId}`, { method: "GET" });
            const nextStatus = typeof data?.status === "string" ? data.status : "unknown";
            setStatus(nextStatus);
            if (TERMINAL_STATUSES.has(nextStatus)) {
                clearTimeoutRef();
                requestIdRef.current = null;
                if (typeof window !== "undefined") {
                    window.sessionStorage.removeItem(testEmailStorageKey(uid));
                }
            }
        } catch (error) {
            if (error?.code === "connection_error" || error?.status === 503) {
                setStatus("unavailable");
                clearTimeoutRef();
            } else {
                setStatus("error");
                clearTimeoutRef();
            }
        }
    }, [uid, clearTimeoutRef]);

    useEffect(() => {
        if (!uid || typeof window === "undefined") {
            return undefined;
        }
        const recovered = window.sessionStorage.getItem(testEmailStorageKey(uid));
        if (recovered) {
            requestIdRef.current = recovered;
            setStatus("pending");
            void lookup(recovered);
        }
        return undefined;
    }, [uid, lookup]);

    useEffect(() => clearTimeoutRef, [clearTimeoutRef]);

    const sendTestEmail = useCallback(async () => {
        if (!uid || requestIdRef.current !== null) {
            return;
        }
        const requestId = crypto.randomUUID();
        requestIdRef.current = requestId;
        setStatus("sending");
        if (typeof window !== "undefined") {
            window.sessionStorage.setItem(testEmailStorageKey(uid), requestId);
        }
        timeoutRef.current = setTimeout(() => {
            timeoutRef.current = null;
            setStatus("timeout");
        }, timeoutMs);

        try {
            const data = await requestLastOrders("api/diagnostics/email", {
                body: { request_id: requestId },
            });
            if (TERMINAL_STATUSES.has(data?.status)) {
                setStatus(data.status);
                clearTimeoutRef();
                requestIdRef.current = null;
                if (typeof window !== "undefined") {
                    window.sessionStorage.removeItem(testEmailStorageKey(uid));
                }
                return;
            }
            setStatus(data?.status === "pending" ? "pending" : "unknown");
            await lookup(requestId);
        } catch (error) {
            clearTimeoutRef();
            if (error?.code === "connection_error" || error?.status === 503) {
                setStatus("unavailable");
            } else {
                setStatus("error");
            }
            requestIdRef.current = null;
        }
    }, [uid, timeoutMs, clearTimeoutRef, lookup]);

    return { status, address, sendTestEmail };
}
