// @ts-check

import { useState } from "react";
import styles from "./chat.module.css"
import Button from "../UI/Button";
import useOnlineStatus from "../../hooks/useOnlineStatus";
import { requestLastOrders } from "../../utils/lastOrdersApi";

/** @typedef {import('./ChatBox').ChatScope} ChatScope */

const MAX_CHAT_MESSAGE_BYTES = 4096;

/**
 * @param {{ scroll: { current: { scrollIntoView: (options?: ScrollIntoViewOptions) => void } | null }, scope?: ChatScope, onSent?: () => void }} props
 */
const SendMessage = ({ scroll, scope, onSent }) => {
  const [message, setMessage] = useState("");
  const [sendState, setSendState] = useState("idle");
  const [statusMessage, setStatusMessage] = useState("");
  const { isOnline } = useOnlineStatus();
  const messageBytes = new TextEncoder().encode(message).byteLength;

  const sendMessage = async (event) => {
    event.preventDefault();
    if (!isOnline) {
      setSendState("failure");
      setStatusMessage("You are offline. Reconnect before sending this message.");
      return;
    }
    if (message.trim() === "") {
      setSendState("failure");
      setStatusMessage("Enter valid message.");
      return;
    }
    if (messageBytes > MAX_CHAT_MESSAGE_BYTES) {
      setSendState("failure");
      setStatusMessage("Message must be no more than 4096 bytes.");
      return;
    }

    const publicScopeType = scope?.scopeType === "meet" || scope?.scopeType === "event"
      ? "meet"
      : "global";
    const publicScopeId = scope?.scopeId || (publicScopeType === "global" ? "main" : "");
    if (!publicScopeId) {
      setSendState("failure");
      setStatusMessage("This chat has no valid scope.");
      return;
    }

    setSendState("pending");
    setStatusMessage("");
    try {
      await requestLastOrders(`/api/chat/${encodeURIComponent(publicScopeType)}/${encodeURIComponent(publicScopeId)}/messages`, {
        method: "POST",
        body: { text: message },
      });
      setMessage("");
      setSendState("idle");
      setStatusMessage("");
      if (onSent) onSent();
      else scroll.current?.scrollIntoView({ behavior: "smooth", block: "end" });
    } catch (error) {
      const uncertain = error?.code === "connection_error"
        || error?.code === "token_error"
        || error?.code === "signed_out"
        || error?.code === "internal_error"
        || (error?.code === "backend_error" && typeof error?.status === "number" && error.status >= 500)
        || error?.code === "invalid_response"
        || (typeof error?.status === "number" && error.status >= 500);
      if (uncertain) {
        setSendState("uncertain");
        setStatusMessage("The message result is uncertain: it may have been sent. Do not resend automatically.");
      } else {
        setSendState("failure");
        setStatusMessage(error?.message || "Unable to send the message. Please try again.");
      }
    }
  }

  const isPending = sendState === "pending";
  const sendDisabled = !isOnline || isPending;

  return (
    <form onSubmit={(event) => { void sendMessage(event); }} className={styles.sendMessage}>
      <label htmlFor="messageInput" hidden>
        Enter Message
      </label>
      <div className="input-group">
        <input
          id="messageInput"
          name="messageInput"
          type="text"
          className="form-control"
          placeholder="Type message..."
          value={message}
          onChange={(event) => {
            setMessage(event.target.value);
            if (sendState !== "pending") {
              setSendState("idle");
              setStatusMessage("");
            }
          }}
          aria-label="Chat message"
          disabled={isPending}
        />
        <Button
          type="submit"
          variant="primary"
          className="px-3"
          disabled={sendDisabled}
          title={!isOnline ? "You're offline - messages can't be sent right now" : undefined}
        >
          {isPending ? "Sending" : "Send"}
        </Button>
      </div>
      <div className="d-flex justify-content-between align-items-start gap-2 mt-1">
        <small className={messageBytes > MAX_CHAT_MESSAGE_BYTES ? "text-danger" : "text-body-secondary"}>
          {messageBytes} / {MAX_CHAT_MESSAGE_BYTES} bytes
        </small>
        {!isOnline && (
          <small role="alert" className="text-danger text-end">You are offline. Reconnect before sending.</small>
        )}
        {isOnline && statusMessage && (
          <small role="alert" className={sendState === "uncertain" ? "text-warning text-end" : "text-danger text-end"}>
            {statusMessage}
          </small>
        )}
      </div>
    </form>
  );
};

export default SendMessage;
