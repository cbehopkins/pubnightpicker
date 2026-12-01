import { useEffect, useRef, useState } from "react";
import {
    query,
    collection,
    orderBy,
    onSnapshot,
    limit,
    where,
} from "firebase/firestore";
import { db } from "../../firebase";
import Message from "./Message";
import SendMessage from "./SendMessage";
import useUsers from "../../hooks/useUsers";
import styles from "./chat.module.css"


/** @typedef {{ scopeType: "global" | "meet" | "event", scopeId: string }} ChatScope */

/** @param {{ scope?: ChatScope }} props */
const ChatBox = ({ scope }) => {
    const [messages, setMessages] = useState([]);
    const users = useUsers();
    const scroll = useRef();
    const successfullyDeletedIds = useRef(new Map());

    const scopeType = scope?.scopeType ?? "global";
    const scopeId = scope?.scopeId ?? "main";
    const publicScopeType = scopeType === "event" || scopeType === "meet" ? "meet" : "global";
    const publicScopeId = publicScopeType === "meet" ? scopeId : "main";
    const scopeKey = `${publicScopeType}:${publicScopeId}`;

    useEffect(() => {
        setMessages([]);
    }, [scopeType, scopeId]);

    useEffect(() => {
        let q;
        if (scopeType === "event" || scopeType === "meet") {
            q = query(
                collection(db, "messages"),
                where("scopeType", "==", "event"),
                where("scopeId", "==", scopeId),
                orderBy("createdAt", "desc"),
                limit(50)
            );
        } else {
            q = query(
                collection(db, "messages"),
                where("scopeType", "==", "global"),
                where("scopeId", "==", "main"),
                orderBy("createdAt", "desc"),
                limit(50)
            );
        }

        const unsubscribe = onSnapshot(q, (QuerySnapshot) => {
            const fetchedMessages = [];
            QuerySnapshot.forEach((doc) => {
                fetchedMessages.push({ ...doc.data(), id: doc.id });
            });
            const sortedMessages = fetchedMessages.sort(
                (a, b) => a.createdAt - b.createdAt
            );
            const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
            setMessages(sortedMessages.filter((message) => !deletedIds.has(message.id)));
        });
        return unsubscribe;
    }, [scopeType, scopeId, scopeKey]);

    return (<div className={styles.chatBox}>
        <div className={styles.messagesWrapper}>
            <div >
                {messages?.map((message) => (
                    <Message
                        key={message.id}
                        message={message}
                        users={users}
                        scope={scope ?? { scopeType: "global", scopeId: "main" }}
                        onDeleted={(messageId) => {
                            const deletedIds = successfullyDeletedIds.current.get(scopeKey) ?? new Set();
                            deletedIds.add(messageId);
                            successfullyDeletedIds.current.set(scopeKey, deletedIds);
                            setMessages((currentMessages) => currentMessages.filter((message) => message.id !== messageId));
                        }}
                    />
                ))}
            </div>
            {/* when a new message enters the chat, the screen scrolls down to the scroll div */}
            <span ref={scroll}></span>
        </div>
        <div><SendMessage scroll={scroll} scope={scope} /></div>
    </div>
    );
};

export default ChatBox;
