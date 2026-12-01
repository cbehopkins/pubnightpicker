import { useEffect, useRef, useState } from "react";
import Message from "./Message";
import SendMessage from "./SendMessage";
import useUsers from "../../hooks/useUsers";
import useRole from "../../hooks/useRole";
import { LastOrdersApiError, requestLastOrders, streamLastOrders } from "../../utils/lastOrdersApi";
import styles from "./chat.module.css"

/** @typedef {{ scopeType: "global" | "meet" | "event", scopeId: string }} ChatScope */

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
                .map((message) => ({
                    id: message.id,
                    uid: message.author_user_id,
                    name: message.display_name,
                    text: message.text,
                }));
            setMessages(mappedMessages);
            hasSnapshot.current = true;
            setViewState(mappedMessages.length === 0 ? "empty" : "ready");
            setStatusMessage("");
            if (isStreamSnapshot) {
                streamCursor = typeof event?.id === "string" && event.id.length > 0
                    ? event.id
                    : payload.cursor;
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
                    setViewState(messages.length === 0 ? "loading" : "unavailable");
                    setStatusMessage("Chat is temporarily unavailable. Reconnecting automatically.");
                }
            });
        };

        hasSnapshot.current = false;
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
            {viewState === "empty" && (
                <div role="status" className="text-body-secondary">No messages yet.</div>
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
                                setMessages((currentMessages) => currentMessages.filter((currentMessage) => currentMessage.id !== messageId));
                                if (messages.length === 1) setViewState("empty");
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
