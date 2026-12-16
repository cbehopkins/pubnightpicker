import { fetchEventSource } from "@microsoft/fetch-event-source";
import { auth } from "../firebase";
import { LastOrdersApiError, lastOrdersApiURL } from "./lastOrdersApiURL";
import { forgetGroupMembership, rememberGroupMembership } from "./defaultGroupMembershipCache";
import { startLastOrdersRequest } from "./lastOrdersConnection";

export { LastOrdersApiError, lastOrdersApiURL } from "./lastOrdersApiURL";

/**
 * @param {string} path
 * @param {import("@microsoft/fetch-event-source").FetchEventSourceInit & { allowAnonymous?: boolean, query?: ConstructorParameters<typeof URLSearchParams>[0] | null }} [options]
 * @returns {Promise<void>}
 */
export function streamLastOrders(path, { allowAnonymous = false, query = null, ...options } = {}) {
    const user = auth.currentUser;
    if (!user && !allowAnonymous) {
        throw new LastOrdersApiError("signed_out", "Please sign in before contacting Last Orders.");
    }
    const userID = user?.uid;
    const callerSignal = options.signal;
    const { signal: _callerSignal, ...fetchOptions } = options;
    const authenticatedFetch = async (input, init = {}) => {
        init.signal?.throwIfAborted();
        if (auth.currentUser?.uid !== userID) {
            throw new LastOrdersApiError("signed_out", "Your sign-in session changed. Please try again.");
        }
        const headers = new Headers(init.headers);
        if (user) {
            let token;
            try {
                token = await user.getIdToken();
            } catch {
                if (auth.currentUser?.uid !== userID) {
                    throw new LastOrdersApiError("signed_out", "Your sign-in session changed. Please try again.");
                }
                throw new LastOrdersApiError("token_error", "Unable to obtain a sign-in token. Please sign in again.");
            }
            init.signal?.throwIfAborted();
            if (auth.currentUser?.uid !== userID) {
                throw new LastOrdersApiError("signed_out", "Your sign-in session changed. Please try again.");
            }
            headers.set("Authorization", `Bearer ${token}`);
        }
        return fetch(input, {
            ...init,
            headers,
            credentials: "omit",
            cache: "no-store",
            redirect: "error",
        });
    };

    let internalController = null;
    let closed = false;

    const start = () => {
        if (closed || callerSignal?.aborted || (typeof document !== "undefined" && document.visibilityState === "hidden")) return null;
        internalController?.abort();
        internalController = new AbortController();
        const guardedOptions = {
            ...fetchOptions,
            onopen: async (response) => {
                if (internalController?.signal.aborted || (typeof document !== "undefined" && document.visibilityState === "hidden")) return;
                if (fetchOptions.onopen) await fetchOptions.onopen(response);
            },
            onmessage: (event) => {
                if (internalController?.signal.aborted || (typeof document !== "undefined" && document.visibilityState === "hidden")) return;
                fetchOptions.onmessage?.(event);
            },
            onclose: () => {
                if (internalController?.signal.aborted || (typeof document !== "undefined" && document.visibilityState === "hidden")) return;
                fetchOptions.onclose?.();
            },
            onerror: (error) => {
                if (internalController?.signal.aborted || (typeof document !== "undefined" && document.visibilityState === "hidden")) return;
                return fetchOptions.onerror?.(error);
            },
        };
        const streamPromise = fetchEventSource(lastOrdersApiURL(path, query), {
            ...guardedOptions,
            signal: internalController.signal,
            headers: { Accept: "text/event-stream", ...fetchOptions.headers },
            credentials: "omit",
            cache: "no-store",
            redirect: "error",
            openWhenHidden: true,
            fetch: authenticatedFetch,
        });
        return Promise.resolve(streamPromise).catch(() => undefined);
    };

    const onVisibilityChange = () => {
        if (typeof document === "undefined") return;
        if (document.visibilityState === "hidden") {
            internalController?.abort();
            internalController = null;
        } else {
            start();
        }
    };

    const stop = () => {
        closed = true;
        internalController?.abort();
        internalController = null;
        if (typeof document !== "undefined") document.removeEventListener("visibilitychange", onVisibilityChange);
    };

    callerSignal?.addEventListener("abort", stop, { once: true });
    if (typeof document !== "undefined") document.addEventListener("visibilitychange", onVisibilityChange);
    return start() || Promise.resolve();
}

export async function requestLastOrders(path, {
    method = "POST",
    body = null,
    contentType = "application/json",
    ifMatch = null,
    query = null,
    allowAnonymous = false,
    groupId = null,
    signal = new AbortController().signal,
} = {}) {
    const url = lastOrdersApiURL(path, query);
    const user = auth.currentUser;
    if (allowAnonymous && method !== "GET") {
        throw new LastOrdersApiError("invalid_request", "Anonymous requests are only permitted for GET.");
    }
    if (!user && !allowAnonymous) {
        throw new LastOrdersApiError("signed_out", "Please sign in before contacting Last Orders.");
    }
    signal.throwIfAborted();
    const ensureCurrentSession = () => {
        signal.throwIfAborted();
        if (auth.currentUser?.uid !== user?.uid) {
            throw new LastOrdersApiError("signed_out", "Your sign-in session changed. Please try again.");
        }
    };
    const execute = async () => {
        /** @type {Record<string, string>} */
        let headers = {};
        if (user) {
            let token;
            try {
                token = await user.getIdToken();
            } catch {
                ensureCurrentSession();
                throw new LastOrdersApiError("token_error", "Unable to obtain a sign-in token. Please sign in again.");
            }
            ensureCurrentSession();
            headers = { Authorization: `Bearer ${token}` };
        }
        ensureCurrentSession();
        const hasBody = body !== null || method === "POST";
        if (ifMatch !== null) {
            headers["If-Match"] = `"${ifMatch}"`;
        }
        if (hasBody) {
            headers["Content-Type"] = contentType;
        }
        let response;
        try {
            response = await fetch(url, {
                method,
                headers,
                ...(hasBody ? { body: JSON.stringify(body) } : {}),
                credentials: "omit",
                cache: "no-store",
                redirect: "error",
                signal,
            });
        } catch {
            ensureCurrentSession();
            throw new LastOrdersApiError("connection_error", "Unable to connect to Last Orders. Check the backend URL, connection and allowed origins.");
        }
        ensureCurrentSession();
        if (!response.ok) {
            let errorData = null;
            const errorContentType = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
            if (errorContentType === "application/json") {
                try {
                    errorData = await response.json();
                } catch {
                    ensureCurrentSession();
                }
            }
            const apiError = errorData?.error;
            const code = typeof apiError?.code === "string" ? apiError.code : null;
            if (response.status === 401) {
                throw new LastOrdersApiError("unauthenticated", "Last Orders refused your sign-in token. Please sign in again.", { status: 401 });
            }
            throw new LastOrdersApiError(
                code || (response.status === 403 ? "forbidden" : "backend_error"),
                typeof apiError?.message === "string" ? apiError.message : "Last Orders could not complete the request. Please try again.",
                {
                    status: response.status,
                    fields: Array.isArray(apiError?.fields) ? apiError.fields : undefined,
                    currentVenue: errorData?.current_venue,
                },
            );
        }
        if (response.status === 204) {
            return undefined;
        }
        const responseContentType = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
        if (responseContentType !== "application/json") {
            throw new LastOrdersApiError("invalid_response", "Last Orders returned an unexpected response.");
        }
        let data;
        try {
            data = await response.json();
        } catch {
            ensureCurrentSession();
            throw new LastOrdersApiError("invalid_response", "Last Orders returned an unexpected response.");
        }
        ensureCurrentSession();
        return data;
    };

    const withAbort = async (operation) => {
        signal.throwIfAborted();
        let abort;
        const aborted = new Promise((_, reject) => {
            abort = () => reject(signal.reason);
            signal.addEventListener("abort", abort, { once: true });
        });
        try {
            return await Promise.race([operation, aborted]);
        } finally {
            signal.removeEventListener("abort", abort);
        }
    };

    const finishRequest = startLastOrdersRequest(method);
    try {
        return await withAbort(execute());
    } catch (error) {
        if (error?.code !== "group_membership_required" || !groupId || !user) throw error;

        forgetGroupMembership(user.uid, groupId);
        await withAbort(requestLastOrders(`/api/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(user.uid)}`, {
            method: "PUT",
            signal,
        }));
        ensureCurrentSession();
        rememberGroupMembership(user.uid, groupId);
        return await withAbort(execute());
    } finally {
        finishRequest();
    }
}
