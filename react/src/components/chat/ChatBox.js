import { useEffect, useRef, useState } from "react";
import Message from "./Message";
import SendMessage from "./SendMessage";
import useUsers from "../../hooks/useUsers";
import useRole from "../../hooks/useRole";
import { LastOrdersApiError, requestLastOrders, streamLastOrders } from "../../utils/lastOrdersApi";
import styles from "./chat.module.css"

/** @typedef {{ scopeType: "global" | "meet" | "event", scopeId: string }} ChatScope */

const mapChatMessage = (message) => ({
    id: message.id,
    uid: message.author_user_id,
    name: message.display_name,
    text: message.text,
    createdAt: message.created_at,
});

const mergeMessagesById = (existingMessages, incomingMessages) => {
    const merged = new Map();
    existingMessages.forEach((message) => {
        if (message?.id) merged.set(message.id, message);
    });
    incomingMessages.forEach((message) => {
        if (message?.id) merged.set(message.id, message);
    });
    return Array.from(merged.values()).sort((left, right) => {
        const leftCreated = typeof left.createdAt === "string" ? left.createdAt : "";
        const rightCreated = typeof right.createdAt === "string" ? right.createdAt : "";
        const createdComparison = leftCreated.localeCompare(rightCreated);
        return createdComparison !== 0 ? createdComparison : left.id.localeCompare(right.id);
    });
};

/** @param {{ scope?: ChatScope }} props */
const ChatBox = ({ scope }) => {
    const [messages, setMessages] = useState([]);
    const [viewState, setViewState] = useState("loading");
    const [statusMessage, setStatusMessage] = useState("");
    const users = useUsers();
    const canChat = useRole("canChat");
    const scroll = useRef();
    const successfullyDeletedIds = useRef(new Map());
    const hasSnapshot = useRef(false);
    const reconciledOlder = useRef([]);
    const unreconciledOlder = useRef([]);
    const newestMessages = useRef([]);
    const olderCursor = useRef(null);
    const snapshotSignature = useRef("");
    const backfillActive = useRef(false);
    const backfillHistoryRef = useRef(null);
    const [hasUnreconciledRange, setHasUnreconciledRange] = useState(false);
    const [historyLoading, setHistoryLoading] = useState(false);

    const scopeType = scope?.scopeType ?? "global";
    const scopeId = scope?.scopeId ?? "main";
    const publicScopeType = scopeType === "event" || scopeType === "meet" ? "meet" : "global";
    const publicScopeId = publicScopeType === "meet" ? scopeId : "main";
    const scopeKey = `${publicScopeType}:${publicScopeId}`;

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

        const applyHistoryPage = (page) => {
            if (!active || page?.scope_type !== publicScopeType || page?.scope_id !== publicScopeId || !Array.isArray(page.messages)) {
                return null;
            }
            const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
            const pageMessages = page.messages
                .filter((message) => message && typeof message.id === "string" && !deletedIds.has(message.id))
                .map(mapChatMessage);
            return { pageMessages, nextCursor: typeof page.next_cursor === "string" ? page.next_cursor : null };
        };

        const replaceVisibleMessages = (newest, reconciled, unreconciled) => {
            reconciledOlder.current = reconciled;
            unreconciledOlder.current = unreconciled;
            setHasUnreconciledRange(unreconciled.length > 0);
            const visible = mergeMessagesById(reconciled, newest);
            setMessages(visible);
            if (visible.length === 0) {
                setViewState("empty");
            } else {
                setViewState("ready");
            }
        };

        const backfillHistory = async (automatic = true) => {
            if (!active || backfillActive.current) return;
            backfillActive.current = true;
            setHistoryLoading(true);
            try {
                let cursor = olderCursor.current;
                let newestForView = newestMessages.current;

                if (automatic) {
                    const newestPage = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
                        method: "GET",
                        signal: controller.signal,
                    });
                    if (!active) return;
                    const newestResult = applyHistoryPage(newestPage);
                    if (!newestResult) {
                        setViewState("unavailable");
                        setStatusMessage("The chat response was not for the requested scope.");
                        return;
                    }
                    newestForView = mergeMessagesById(newestResult.pageMessages, newestMessages.current);
                    newestMessages.current = newestForView;
                    cursor = newestResult.nextCursor;
                } else if (!cursor) {
                    replaceVisibleMessages(newestMessages.current, reconciledOlder.current, []);
                    return;
                }

                let reconciled = reconciledOlder.current;
                let pagesFetched = 0;
                const pageLimit = automatic ? 5 : 1;

                while (active && cursor && pagesFetched < pageLimit) {
                    const page = await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages?cursor=${encodeURIComponent(cursor)}`, {
                        method: "GET",
                        signal: controller.signal,
                    });
                    if (!active) return;
                    const result = applyHistoryPage(page);
                    if (!result) {
                        setViewState("unavailable");
                        setStatusMessage("The chat response was not for the requested scope.");
                        return;
                    }
                    reconciled = mergeMessagesById(reconciled, result.pageMessages);
                    cursor = result.nextCursor;
                    pagesFetched += 1;
                }

                olderCursor.current = cursor;
                const remainingRange = cursor
                    ? [{ id: "unreconciled-range", text: "Older messages remain unreconciled." }]
                    : [];
                replaceVisibleMessages(newestForView, reconciled, remainingRange);
            } catch (error) {
                if (!active || controller.signal.aborted) return;
                setViewState(hasSnapshot.current ? "unavailable" : "loading");
                setStatusMessage(error?.message || "Chat history could not be reconciled.");
            } finally {
                backfillActive.current = false;
                if (active) setHistoryLoading(false);
            }
        };
        backfillHistoryRef.current = backfillHistory;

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
                .map(mapChatMessage);
            const previousNewest = newestMessages.current;
            const previousLoaded = mergeMessagesById(reconciledOlder.current, previousNewest);
            const previousOldest = previousLoaded.length > 0 ? previousLoaded[0] : null;
            const nextOldest = mappedMessages.length > 0 ? mappedMessages[0] : null;
            const signature = mappedMessages.map((message) => message.id).join("|");
            const repeatedSnapshot = snapshotSignature.current === signature;
            const boundaryMoved = !repeatedSnapshot && Boolean(previousOldest && nextOldest && previousOldest.id !== nextOldest.id);

            if (!repeatedSnapshot) {
                reconciledOlder.current = mergeMessagesById(reconciledOlder.current, previousNewest);
            }
            newestMessages.current = mappedMessages;
            snapshotSignature.current = signature;
            replaceVisibleMessages(mappedMessages, reconciledOlder.current, unreconciledOlder.current);
            hasSnapshot.current = true;
            setViewState(mappedMessages.length === 0 ? "empty" : "ready");
            setStatusMessage("");
            if (isStreamSnapshot) {
                streamCursor = typeof event?.id === "string" && event.id.length > 0
                    ? event.id
                    : payload.cursor;
                if (reconnecting || boundaryMoved) {
                    reconnecting = false;
                    void backfillHistory(true);
                }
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
                        streamController = null;
                        connection.abort();
                        streamCursor = null;
                        reconnecting = true;
                        hasSnapshot.current = false;
                        setMessages([]);
                        setViewState("loading");
                        setStatusMessage("Chat changed. Reconnecting...");
                        queueMicrotask(() => {
                            if (active) startStream();
                        });
                        return;
                    }
                    if (event.event !== "chat_messages") return;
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
        reconciledOlder.current = [];
        unreconciledOlder.current = [];
        newestMessages.current = [];
        olderCursor.current = null;
        snapshotSignature.current = "";
        backfillActive.current = false;
        setHasUnreconciledRange(false);
        setHistoryLoading(false);
        setMessages([]);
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
            if (typeof page.next_cursor === "string" && page.next_cursor.length > 0) {
                olderCursor.current = page.next_cursor;
                void backfillHistory(true);
            }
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
        <div className={styles.messagesWrapper}>
            {(viewState === "loading" || viewState === "capacity") && (
                <div role="status" className="text-body-secondary">{statusMessage || "Loading chat..."}</div>
            )}
            {viewState === "empty" && !hasUnreconciledRange && (
                <div role="status" className="text-body-secondary">No messages yet.</div>
            )}
            {hasUnreconciledRange && (
                <div role="status" className="text-warning border-top border-bottom py-2 my-2">
                    Older messages remain unreconciled. Load more to join this range.
                    <button
                        type="button"
                        className="btn btn-sm btn-outline-secondary ms-2"
                        disabled={historyLoading}
                        onClick={() => void backfillHistoryRef.current?.(false)}
                    >
                        {historyLoading ? "Loading older messages..." : "Load older messages"}
                    </button>
                </div>
            )}
            {(viewState === "permission" || viewState === "unavailable") && (
                <div role="alert" className="text-danger">{statusMessage}</div>
            )}
            {viewState !== "loading" && viewState !== "permission" && (
                <div>
                    {messages.map((message) => (
                        <Message
                            key={message.id}
                            message={message}
                            users={users}
                            scope={publicScope}
                            onDeleted={(messageId) => {
                                const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
                                deletedIds.add(messageId);
                                successfullyDeletedIds.current.set(scopeKey, deletedIds);
                                newestMessages.current = newestMessages.current.filter((message) => message.id !== messageId);
                                reconciledOlder.current = reconciledOlder.current.filter((message) => message.id !== messageId);
                                unreconciledOlder.current = unreconciledOlder.current.filter((message) => message.id !== messageId);
                                setMessages((currentMessages) => {
                                    const remainingMessages = currentMessages.filter((currentMessage) => currentMessage.id !== messageId);
                                    if (remainingMessages.length === 0 && unreconciledOlder.current.length === 0) {
                                        setViewState("empty");
                                    }
                                    return remainingMessages;
                                });
                            }}
                        />
                    ))}
                </div>
            )}
            <span ref={scroll}></span>
        </div>
        {canChat && viewState !== "permission" && viewState !== "unavailable" && viewState !== "capacity" && (
            <div><SendMessage scroll={scroll} scope={publicScope} /></div>
        )}
    </div>
    );
};

export default ChatBox;
