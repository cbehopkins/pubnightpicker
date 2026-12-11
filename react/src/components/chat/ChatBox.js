import { useEffect, useLayoutEffect, useRef, useState } from "react";
import Message from "./Message";
import SendMessage from "./SendMessage";
import useRole from "../../hooks/useRole";
import { LastOrdersApiError, requestLastOrders, streamLastOrders } from "../../utils/lastOrdersApi";
import { clearPublicProfileCache, fetchPublicProfile, getCachedPublicProfile } from "../../utils/publicProfiles";
import styles from "./chat.module.css"

/** @typedef {{ scopeType: "global" | "meet" | "event", scopeId: string }} ChatScope */

const mapMessage = (message) => ({
    id: message.id,
    uid: message.author_user_id,
    name: message.display_name,
    text: message.text,
    createdAt: message.created_at,
});

const reconcileMessages = (existingMessages, incomingMessages) => {
    const byId = new Map();
    existingMessages.forEach((message) => byId.set(message.id, message));
    incomingMessages.forEach((message) => byId.set(message.id, message));
    return [...byId.values()].sort((left, right) => {
        const leftTime = typeof left.createdAt === "string" ? left.createdAt : "";
        const rightTime = typeof right.createdAt === "string" ? right.createdAt : "";
        if (leftTime !== rightTime) return leftTime.localeCompare(rightTime);
        return left.id.localeCompare(right.id);
    });
};

/** @param {{ scope?: ChatScope }} props */
const ChatBox = ({ scope }) => {
    const [messages, setMessages] = useState([]);
    const [viewState, setViewState] = useState("loading");
    const [statusMessage, setStatusMessage] = useState("");
    const [historyStatus, setHistoryStatus] = useState("idle");
    const [historyError, setHistoryError] = useState("");
    const [profileUsers, setProfileUsers] = useState({});
    const canChat = useRole("canChat");
    const scroll = useRef(null);
    const messagesWrapper = useRef(null);
    const followingLatest = useRef(true);
    const historyScrollPosition = useRef(null);
    const successfullyDeletedIds = useRef(new Map());
    const hasSnapshot = useRef(false);
    const newestMessages = useRef([]);
    const historyMessages = useRef([]);
    const nextHistoryCursor = useRef(null);
    const historyPageCount = useRef(0);
    const loadedHistoryCursors = useRef([]);

    const scopeType = scope?.scopeType ?? "global";
    const scopeId = scope?.scopeId ?? "main";
    const publicScopeType = scopeType === "event" || scopeType === "meet" ? "meet" : "global";
    const publicScopeId = publicScopeType === "meet" ? scopeId : "main";
    const scopeKey = `${publicScopeType}:${publicScopeId}`;

    useEffect(() => {
        const uids = Array.from(new Set(messages
            .map((message) => message.uid)
            .filter((uid) => typeof uid === "string" && uid.length > 0)));
        if (uids.length === 0) return;

        let active = true;
        const missing = uids.filter((uid) => !getCachedPublicProfile(uid));
        const cached = uids.reduce((profiles, uid) => {
            const profile = getCachedPublicProfile(uid);
            if (profile) profiles[uid] = profile;
            return profiles;
        }, {});
        if (Object.keys(cached).length > 0) {
            setProfileUsers((current) => ({ ...current, ...cached }));
        }

        void Promise.all(missing.map(async (uid) => {
            try {
                const profile = await fetchPublicProfile(uid);
                return [uid, profile];
            } catch {
                return [uid, {}];
            }
        })).then((entries) => {
            if (!active) return;
            setProfileUsers((current) => {
                const next = { ...current };
                entries.forEach(([uid, profile]) => {
                    next[uid] = profile;
                });
                return next;
            });
        });

        return () => {
            active = false;
        };
    }, [messages]);

    useEffect(() => {
        return () => {
            clearPublicProfileCache();
        };
    }, []);

    useLayoutEffect(() => {
        const wrapper = messagesWrapper.current;
        if (!wrapper) return;
        const previous = historyScrollPosition.current;
        if (previous) {
            wrapper.scrollTop = previous.top + wrapper.scrollHeight - previous.height;
            historyScrollPosition.current = null;
        } else if (followingLatest.current) {
            wrapper.scrollTop = wrapper.scrollHeight;
        }
    }, [messages, viewState]);

    const refreshLoadedHistory = async () => {
        const pagesToRefresh = historyPageCount.current;
        if (pagesToRefresh === 0) return;

        setHistoryStatus("loading");
        setHistoryError("");
        let cursor = null;
        let refreshedHistory = [];
        const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();

        try {
            const cursorsToRefresh = [null, ...loadedHistoryCursors.current].slice(0, 5);
            for (const requestedCursor of cursorsToRefresh) {
                const page = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
                    method: "GET",
                    query: requestedCursor ? { cursor: requestedCursor } : null,
                });
                if (page?.scope_type !== publicScopeType || page?.scope_id !== publicScopeId) {
                    throw new Error("The chat response was not for the requested scope.");
                }
                if (!Array.isArray(page.messages)) {
                    throw new Error("Last Orders returned an invalid chat page.");
                }
                const mappedPage = page.messages
                    .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                    .map(mapMessage);
                refreshedHistory = reconcileMessages(refreshedHistory, mappedPage);
                cursor = typeof page.next_cursor === "string" && page.next_cursor.length > 0 ? page.next_cursor : null;
                if (!requestedCursor && !cursor) break;
            }
            const hasExcessPages = [null, ...loadedHistoryCursors.current].length > cursorsToRefresh.length;
            historyMessages.current = refreshedHistory;
            nextHistoryCursor.current = cursor;
            loadedHistoryCursors.current = cursorsToRefresh.filter((requestedCursor) => requestedCursor !== null);
            historyPageCount.current = cursorsToRefresh.length;
            setHistoryStatus(cursor ? (hasExcessPages ? "unreconciled" : "idle") : "exhausted");
            setHistoryError("");
            setMessages(reconcileMessages(refreshedHistory, newestMessages.current).filter((message) => !deletedIds.has(message.id)));
        } catch (error) {
            setHistoryStatus("failed");
            setHistoryError(error?.message || "Unable to load older messages.");
        }
    };

    const loadOlderMessages = async () => {
        if (historyStatus === "loading" || historyStatus === "exhausted") return;
        const cursor = nextHistoryCursor.current;
        if (!cursor) {
            setHistoryStatus("exhausted");
            return;
        }

        const previousHeight = messagesWrapper.current?.scrollHeight;
        setHistoryStatus("loading");
        setHistoryError("");
        try {
            const page = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
                method: "GET",
                query: { cursor },
            });
            if (page?.scope_type !== publicScopeType || page?.scope_id !== publicScopeId) {
                throw new Error("The chat response was not for the requested scope.");
            }
            if (!Array.isArray(page.messages)) {
                throw new Error("Last Orders returned an invalid chat page.");
            }

            const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
            const olderMessages = page.messages
                .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                .map(mapMessage);
            historyMessages.current = reconcileMessages(historyMessages.current, olderMessages)
                .filter((message) => !deletedIds.has(message.id));
            if (typeof cursor === "string" && cursor.length > 0) {
                loadedHistoryCursors.current = [...new Set([...loadedHistoryCursors.current, cursor])];
            }
            nextHistoryCursor.current = typeof page.next_cursor === "string" && page.next_cursor.length > 0
                ? page.next_cursor
                : null;
            historyPageCount.current += 1;
            const wrapper = messagesWrapper.current;
            if (wrapper && previousHeight !== undefined) {
                historyScrollPosition.current = { top: wrapper.scrollTop, height: previousHeight };
            }
            setHistoryStatus(nextHistoryCursor.current ? "idle" : "exhausted");
            setMessages(reconcileMessages(historyMessages.current, newestMessages.current)
                .filter((message) => !deletedIds.has(message.id)));
        } catch (error) {
            setHistoryStatus("failed");
            setHistoryError(error?.message || "Unable to load older messages.");
        }
    };

    useEffect(() => {
        if (!canChat) {
            setMessages([]);
            setViewState("permission");
            setStatusMessage("You do not have permission to view or post in chat.");
            return;
        }

        if (!scopeId) {
            setMessages([]);
            setViewState("unavailable");
            setStatusMessage("This chat has no valid scope.");
            return;
        }

        const controller = new AbortController();
        let streamController = null;
        let active = true;
        let streamCursor = null;
        let reconnecting = false;
        let backfillActive = false;

        const applySnapshot = (payload, isStreamSnapshot = false, event = null) => {
            if (!active || payload?.scope_type !== publicScopeType || payload?.scope_id !== publicScopeId) return;
            if (!Array.isArray(payload.messages) || (isStreamSnapshot && (
                typeof payload.cursor !== "string"
                || payload.cursor.length === 0
                || (typeof event?.id === "string" && event.id.length > 0 && event.id !== payload.cursor)
            ))) {
                setViewState("unavailable");
                setStatusMessage("Last Orders returned an invalid chat snapshot.");
                return;
            }
            const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
            const mappedMessages = payload.messages
                .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                .map(mapMessage);

            if (isStreamSnapshot) {
                const displaced = newestMessages.current.filter((message) => !mappedMessages.some((nextMessage) => nextMessage.id === message.id));
                historyMessages.current = reconcileMessages(historyMessages.current, displaced)
                    .filter((message) => !deletedIds.has(message.id));
                if ((reconnecting || displaced.length > 0) && !backfillActive) {
                    reconnecting = false;
                    void recoverHistory();
                }
                setHistoryStatus((current) => historyPageCount.current === 0 && !nextHistoryCursor.current
                    ? (current === "failed" ? current : "idle")
                    : current);
            } else {
                historyMessages.current = historyMessages.current.filter((message) => !deletedIds.has(message.id));
                nextHistoryCursor.current = typeof payload.next_cursor === "string" && payload.next_cursor.length > 0
                    ? payload.next_cursor
                    : null;
                setHistoryStatus(nextHistoryCursor.current ? "idle" : "exhausted");
            }

            newestMessages.current = mappedMessages;
            const combinedMessages = reconcileMessages(historyMessages.current, mappedMessages)
                .filter((message) => !deletedIds.has(message.id));
            setMessages(combinedMessages);
            hasSnapshot.current = true;
            setViewState(combinedMessages.length === 0 ? "empty" : "ready");
            setStatusMessage("");
            if (isStreamSnapshot) {
                streamCursor = typeof event?.id === "string" && event.id.length > 0
                    ? event.id
                    : payload.cursor;
            }
        };

        const recoverHistory = async (firstPage = null) => {
            if (!active || backfillActive) return;
            backfillActive = true;
            setHistoryStatus("loading");
            setHistoryError("");
            try {
                let newestPage = firstPage;
                if (!newestPage) {
                    newestPage = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
                        method: "GET",
                        signal: controller.signal,
                    });
                }
                if (!active) return;
                if (newestPage?.scope_type !== publicScopeType || newestPage?.scope_id !== publicScopeId || !Array.isArray(newestPage.messages)) {
                    throw new Error("The chat response was not for the requested scope.");
                }

                const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
                newestMessages.current = newestPage.messages
                    .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                    .map(mapMessage);
                let cursor = typeof newestPage.next_cursor === "string" && newestPage.next_cursor.length > 0
                    ? newestPage.next_cursor
                    : null;
                let reconciled = [];
                let pagesFetched = 0;

                while (active && cursor && pagesFetched < 5) {
                    const page = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
                        method: "GET",
                        signal: controller.signal,
                        query: { cursor },
                    });
                    if (!active) return;
                    if (page?.scope_type !== publicScopeType || page?.scope_id !== publicScopeId || !Array.isArray(page.messages)) {
                        throw new Error("The chat response was not for the requested scope.");
                    }
                    const pageMessages = page.messages
                        .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                        .map(mapMessage);
                    reconciled = reconcileMessages(reconciled, pageMessages);
                    if (typeof cursor === "string" && cursor.length > 0) {
                        loadedHistoryCursors.current = [...new Set([...loadedHistoryCursors.current, cursor])];
                    }
                    cursor = typeof page.next_cursor === "string" && page.next_cursor.length > 0
                        ? page.next_cursor
                        : null;
                    pagesFetched += 1;
                }

                historyMessages.current = reconciled;
                nextHistoryCursor.current = cursor;
                historyPageCount.current = pagesFetched;
                setHistoryStatus(cursor ? "unreconciled" : "exhausted");
                setHistoryError("");
                const recoveredMessages = reconcileMessages(reconciled, newestMessages.current).filter((message) => !deletedIds.has(message.id));
                setMessages(recoveredMessages);
                setViewState(recoveredMessages.length === 0 ? "empty" : "ready");
                setStatusMessage("");
                reconnecting = false;
            } catch (error) {
                if (!active || controller.signal.aborted) return;
                setHistoryStatus("failed");
                setHistoryError(error?.message || "Unable to reconcile chat history.");
            } finally {
                backfillActive = false;
            }
        };

        const startStream = () => {
            if (!active) return;
            streamController = new AbortController();
            const connection = streamController;
            void streamLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/stream`, {
                signal: connection.signal,
                query: streamCursor ? { after: streamCursor } : null,
                onopen: async (response) => {
                    const contentType = response.headers.get("content-type")?.split(";")[0].trim().toLowerCase();
                    if (response.ok && contentType === "text/event-stream") return;
                    const code = response.status === 401 ? "unauthenticated" :
                        response.status === 403 ? "forbidden" :
                            response.status === 404 ? "not_found" :
                                response.status === 503 ? "chat_capacity_exhausted" : "stream_unavailable";
                    throw new LastOrdersApiError(code, code === "not_found" ? "This chat is unavailable." : "Chat is temporarily unavailable.", { status: response.status });
                },
                onmessage: (event) => {
                    if (!active || connection.signal.aborted) return;
                    if (event.event === "view_reset") {
                        clearPublicProfileCache();
                        setProfileUsers({});
                        streamController = null;
                        connection.abort();
                        streamCursor = null;
                        hasSnapshot.current = false;
                        setMessages([]);
                        newestMessages.current = [];
                        historyMessages.current = [];
                        nextHistoryCursor.current = null;
                        historyPageCount.current = 0;
                        loadedHistoryCursors.current = [];
                        setHistoryStatus("idle");
                        setHistoryError("");
                        setViewState("loading");
                        setStatusMessage("Chat changed. Reconnecting...");
                        reconnecting = true;
                        queueMicrotask(async () => {
                            if (!active) return;
                            await recoverHistory();
                            if (active) startStream();
                        });
                        return;
                    }
                    if (event.event !== "chat_messages") return;
                    clearPublicProfileCache();
                    setProfileUsers({});
                    try {
                        applySnapshot(JSON.parse(event.data), true, event);
                    } catch {
                        setViewState("unavailable");
                        setStatusMessage("Last Orders returned an invalid chat snapshot.");
                    }
                },
                onclose: () => {
                    if (!connection.signal.aborted) throw new Error("Chat stream closed unexpectedly.");
                },
                onerror: (error) => {
                    if (!active || connection.signal.aborted) return;
                    const code = error?.code;
                    if (code === "forbidden" || code === "unauthenticated" || code === "signed_out") {
                        setMessages([]);
                        setViewState("permission");
                        setStatusMessage("You do not have permission to view chat.");
                        throw error;
                    }
                    reconnecting = true;
                    void recoverHistory();
                    if (code === "chat_capacity_exhausted") {
                        setViewState("capacity");
                        setStatusMessage("Chat is temporarily at capacity. Reconnecting automatically.");
                        return 5000;
                    }
                    if (code === "not_found") {
                        setViewState("unavailable");
                        setStatusMessage("This chat is unavailable.");
                        throw error;
                    }
                    setViewState(hasSnapshot.current ? "unavailable" : "loading");
                    setStatusMessage("Chat is temporarily unavailable. Reconnecting automatically.");
                    return 5000;
                },
            }).catch((error) => {
                if (!active || connection.signal.aborted) return;
                if (error?.code === "forbidden" || error?.code === "unauthenticated" || error?.code === "signed_out") {
                    setViewState("permission");
                    setStatusMessage("You do not have permission to view chat.");
                } else if (error?.code === "chat_capacity_exhausted") {
                    setViewState("capacity");
                    setStatusMessage("Chat is temporarily at capacity. Reconnecting automatically.");
                } else if (error?.code === "not_found") {
                    setViewState("unavailable");
                    setStatusMessage("This chat is unavailable.");
                } else {
                    setViewState(hasSnapshot.current ? "unavailable" : "loading");
                    setStatusMessage("Chat is temporarily unavailable. Reconnecting automatically.");
                }
            });
        };

        hasSnapshot.current = false;
        followingLatest.current = true;
        historyScrollPosition.current = null;
        setMessages([]);
        newestMessages.current = [];
        historyMessages.current = [];
        nextHistoryCursor.current = null;
        historyPageCount.current = 0;
        loadedHistoryCursors.current = [];
        setHistoryStatus("idle");
        setHistoryError("");
        setViewState("loading");
        setStatusMessage("");

        void requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
            method: "GET",
            signal: controller.signal,
        }).then((page) => {
            if (!active) return;
            if (page?.scope_type !== publicScopeType || page?.scope_id !== publicScopeId) {
                setViewState("unavailable");
                setStatusMessage("The chat response was not for the requested scope.");
                return;
            }
            applySnapshot({ ...page, cursor: null });
            startStream();
        }).catch((error) => {
            if (!active || controller.signal.aborted) return;
            if (error?.code === "forbidden" || error?.code === "unauthenticated" || error?.code === "signed_out") {
                setViewState("permission");
                setStatusMessage("You do not have permission to view chat.");
            } else if (error?.code === "chat_capacity_exhausted") {
                setViewState("capacity");
                setStatusMessage("Chat is temporarily at capacity.");
            } else if (error?.code === "not_found") {
                setViewState("unavailable");
                setStatusMessage("This chat is unavailable.");
            } else {
                setViewState("unavailable");
                setStatusMessage(error?.message || "Chat is temporarily unavailable.");
            }
        });

        return () => {
            active = false;
            controller.abort();
            streamController?.abort();
        };
    }, [canChat, publicScopeType, publicScopeId, scopeId, scopeKey]);

    const publicScope = /** @type {ChatScope} */ ({
        scopeType: /** @type {"global" | "meet"} */ (publicScopeType),
        scopeId: publicScopeId,
    });

    return (<div className={styles.chatBox}>
        <div
            className={styles.messagesWrapper}
            ref={messagesWrapper}
            role="region"
            aria-label="Chat messages"
            onScroll={(event) => {
                const wrapper = event.currentTarget;
                followingLatest.current = wrapper.scrollHeight - wrapper.scrollTop - wrapper.clientHeight <= 48;
            }}
        >
            {(viewState === "loading" || viewState === "capacity") && (
                <div role="status" className="text-body-secondary">{statusMessage || "Loading chat..."}</div>
            )}
            {viewState === "empty" && (
                <div role="status" className="text-body-secondary">No messages yet.</div>
            )}
            {(viewState === "permission" || viewState === "unavailable") && (
                <div role="alert" className="text-danger">{statusMessage}</div>
            )}
            {viewState !== "loading" && viewState !== "permission" && viewState !== "unavailable" && viewState !== "capacity" && (
                <div className="mb-2 text-center">
                    {historyStatus === "loading" && <div role="status" className="text-body-secondary">Loading older messages...</div>}
                    {(historyStatus === "idle" || historyStatus === "unreconciled") && (
                        <>
                            {historyStatus === "unreconciled" && <div role="status" className="text-body-secondary mb-1">Unreconciled older history</div>}
                            <button type="button" className="btn btn-sm btn-outline-secondary" onClick={loadOlderMessages}>Load older messages</button>
                        </>
                    )}
                    {historyStatus === "failed" && (
                        <div>
                            <div role="alert" className="text-danger">{historyError || "Unable to load older messages."}</div>
                            <button type="button" className="btn btn-sm btn-outline-secondary mt-1" onClick={loadOlderMessages}>Retry</button>
                        </div>
                    )}
                    {historyStatus === "exhausted" && <div role="status" className="text-body-secondary">No older messages.</div>}
                </div>
            )}
            {viewState !== "loading" && viewState !== "permission" && (
                <div>
                    {messages.map((message) => (
                        <Message
                            key={message.id}
                            message={message}
                            users={profileUsers}
                            scope={publicScope}
                            onDeleted={(messageId) => {
                                const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
                                deletedIds.add(messageId);
                                successfullyDeletedIds.current.set(scopeKey, deletedIds);
                                setMessages((currentMessages) => {
                                    const remaining = currentMessages.filter((currentMessage) => currentMessage.id !== messageId);
                                    if (remaining.length === 0) setViewState("empty");
                                    return remaining;
                                });
                                newestMessages.current = newestMessages.current.filter((message) => message.id !== messageId);
                                historyMessages.current = historyMessages.current.filter((message) => message.id !== messageId);
                                void refreshLoadedHistory();
                            }}
                        />
                    ))}
                </div>
            )}
            <span ref={scroll}></span>
        </div>
        {canChat && viewState !== "permission" && viewState !== "unavailable" && viewState !== "capacity" && (
            <div><SendMessage scroll={scroll} scope={publicScope} onSent={() => {
                followingLatest.current = true;
                const wrapper = messagesWrapper.current;
                if (wrapper) wrapper.scrollTop = wrapper.scrollHeight;
            }} /></div>
        )}
    </div>
    );
};

export default ChatBox;
