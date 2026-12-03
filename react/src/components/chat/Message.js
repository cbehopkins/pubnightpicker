// @ts-check

import { useState } from "react";
import { useSelector } from "react-redux";
import DeleteIcon from "../../img/x-close-delete.svg";
import useRole from "../../hooks/useRole";
import { getUserFacingErrorMessage } from "../../permissions";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { selectPublicProfilePhotoUrl } from "../../utils/publicProfiles";
import { notifyError } from "../../utils/notify";
import styles from "./chat.module.css"

/** @typedef {import("../../store").RootState} RootState */

/**
 * @typedef {Object} ChatMessage
 * @property {string} id
 * @property {string} uid
 * @property {string=} name
 * @property {string} text
 */

/**
 * @typedef {Object} ChatUser
 * @property {string=} customPhotoUrl
 * @property {string=} photoUrl
 */

/**
 * @param {{ message: ChatMessage, users: Record<string, ChatUser | undefined>, scope?: import("./ChatBox").ChatScope, onDeleted?: (messageId: string) => void }} props
 */
const Message = ({ message, users, scope, onDeleted }) => {
    const [deletePending, setDeletePending] = useState(false);
    const canDeleteAnyMessage = useRole("canDeleteAnyMessage");
    const uid = useSelector(/** @param {RootState} state */(state) => state.auth.uid);
    const avatar = selectPublicProfilePhotoUrl(users[message.uid]) || "/unknown_user.webp";
    const name = message.name || "Name not set"
    const messageFromMe = message.uid === uid
    const deleteAllowed = canDeleteAnyMessage || messageFromMe
    const deleteMessage = async () => {
        if (!deleteAllowed || deletePending) {
            return
        }

        const publicScopeType = scope?.scopeType === "event" || scope?.scopeType === "meet" ? "meet" : "global";
        const scopeId = publicScopeType === "meet" ? scope?.scopeId : "main";
        if (!scopeId) {
            notifyError(getUserFacingErrorMessage(new Error("Missing chat scope"), "Unable to delete this message."));
            return;
        }
        setDeletePending(true);
        try {
            await requestLastOrders(
                `/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(scopeId)}/messages/${encodeURIComponent(message.id)}`,
                { method: "DELETE" }
            );
            onDeleted?.(message.id);
        } catch (error) {
            notifyError(getUserFacingErrorMessage(error, "Unable to delete this message."));
        } finally {
            setDeletePending(false);
        }
    }

    return (
        <div className={`d-flex align-items-start gap-2 mb-3 ${messageFromMe ? "justify-content-end" : ""}`}>
            {!messageFromMe && (
                <img
                    className={styles.chatBubbleLeft}
                    src={avatar}
                    alt="user avatar"
                    referrerPolicy="no-referrer"
                    loading="lazy"
                    decoding="async"
                />
            )}

            <div className={`card shadow-sm ${styles.messageCard} ${messageFromMe ? "bg-primary-subtle border-primary-subtle" : "bg-body-tertiary border"}`}>
                <div className="card-body p-2 p-md-3">
                    <div className="d-flex align-items-start justify-content-between gap-2">
                        <p className={`${styles.userName} text-body-emphasis mb-1`}>{name}</p>
                        {deleteAllowed && (
                            <button
                                className="btn btn-sm btn-link text-danger p-0"
                                onClick={deleteMessage}
                                type="button"
                                aria-label="Delete Message"
                                title={deletePending ? "Deleting Message" : "Delete Message"}
                                disabled={deletePending}
                            >
                                <img src={DeleteIcon} alt="" aria-hidden="true" />
                            </button>
                        )}
                    </div>
                    <p className={`${styles.userMessage} text-body mb-0`}>{message.text}</p>
                </div>
            </div>

            {messageFromMe && (
                <img
                    className={styles.chatBubbleLeft}
                    src={avatar}
                    alt="user avatar"
                    referrerPolicy="no-referrer"
                    loading="lazy"
                    decoding="async"
                />
            )}
        </div>
    );
};

export default Message;
