import { useEffect, useRef, useState } from "react";
import { onAuthStateChanged } from "firebase/auth";
import { auth } from "../../firebase";
import { LastOrdersApiError, requestLastOrders } from "../../utils/lastOrdersApi";

const initialState = { status: "idle", message: "Not checked." };

function PushDiagnosticPanel({ timeoutMs = 60000, preSendDelaySeconds = 5 }) {
    const [result, setResult] = useState(initialState);
    const [countdownSeconds, setCountdownSeconds] = useState(0);
    const countdownTimerRef = useRef(null);
    const countdownRemainingRef = useRef(0);
    const pendingRef = useRef(null);

    useEffect(() => {
        let previousUID = auth.currentUser?.uid;
        const unsubscribe = onAuthStateChanged(auth, (user) => {
            if (user?.uid === previousUID) return;
            previousUID = user?.uid;
            if (countdownTimerRef.current !== null) {
                clearInterval(countdownTimerRef.current);
                countdownTimerRef.current = null;
            }
            countdownRemainingRef.current = 0;
            setCountdownSeconds(0);
            const pending = pendingRef.current;
            pendingRef.current = null;
            if (pending) {
                clearTimeout(pending.timer);
                pending.controller.abort();
            }
            setResult(initialState);
        });
        return () => {
            unsubscribe();
            if (countdownTimerRef.current !== null) clearInterval(countdownTimerRef.current);
            countdownRemainingRef.current = 0;
            const pending = pendingRef.current;
            pendingRef.current = null;
            if (pending) {
                clearTimeout(pending.timer);
                pending.controller.abort();
            }
        };
    }, []);

    async function sendDiagnostic() {
        if (pendingRef.current) return;
        const controller = new AbortController();
        const pending = {
            controller,
            timer: setTimeout(() => controller.abort(new LastOrdersApiError(
                "timeout",
                `Push diagnostic timed out after ${Math.round(timeoutMs / 1000)} seconds. The outcome is unknown; retrying could send another test push.`,
            )), timeoutMs),
        };
        pendingRef.current = pending;
        setResult({ status: "sending", message: "Sending push diagnostic." });
        try {
            const response = await requestLastOrders("api/diagnostics/push", {
                method: "POST",
                body: { request_id: crypto.randomUUID() },
                signal: controller.signal,
            });
            if (pendingRef.current !== pending) return;
            const messages = {
                accepted: {
                    status: "accepted",
                    message: "Push service accepted at least one endpoint request. This does not confirm that a browser displayed it.",
                },
                suppressed: {
                    status: "suppressed",
                    message: "Push diagnostics were suppressed by notification settings. No push request was sent.",
                },
                no_endpoints: {
                    status: "no_endpoints",
                    message: "No eligible push endpoints are registered for your account.",
                },
            };
            const nextResult = messages[response?.status];
            if (!nextResult) {
                throw new LastOrdersApiError("invalid_response", "Last Orders returned an unexpected push diagnostic response.");
            }
            setResult(nextResult);
        } catch (error) {
            if (pendingRef.current !== pending) return;
            const failure = error instanceof LastOrdersApiError
                ? error
                : new LastOrdersApiError("backend_error", "Unable to complete the push diagnostic. Please try again.");
            setResult({ status: failure.code === "timeout" ? "timeout" : "error", message: failure.message });
        } finally {
            clearTimeout(pending.timer);
            if (pendingRef.current === pending) pendingRef.current = null;
        }
    }

    function handleSend() {
        if (pendingRef.current || countdownTimerRef.current !== null) return;
        if (preSendDelaySeconds <= 0) {
            void sendDiagnostic();
            return;
        }
        countdownRemainingRef.current = preSendDelaySeconds;
        setCountdownSeconds(preSendDelaySeconds);
        setResult({ status: "countdown", message: "Preparing push diagnostic." });
        countdownTimerRef.current = setInterval(() => {
            countdownRemainingRef.current -= 1;
            setCountdownSeconds(countdownRemainingRef.current);
            if (countdownRemainingRef.current > 0) return;
            clearInterval(countdownTimerRef.current);
            countdownTimerRef.current = null;
            void sendDiagnostic();
        }, 1000);
    }

    const busy = result.status === "sending" || countdownSeconds > 0;
    const buttonLabel = countdownSeconds > 0
        ? `Sending in ${countdownSeconds}...`
        : result.status === "sending"
            ? "Sending..."
            : result.status === "error" || result.status === "timeout"
                ? "Retry Push Test"
                : "Send Push To Me";

    return (
        <section className="mb-4" aria-labelledby="push-diagnostic-heading">
            <h2 id="push-diagnostic-heading" className="h5 mb-2">Push Diagnostics</h2>
            <p className="mb-3 text-body-secondary">Send a test push notification to your own account.</p>
            <div className="d-flex flex-wrap align-items-center gap-2">
                <button type="button" className="btn btn-outline-secondary" onClick={handleSend} disabled={busy}>
                    {buttonLabel}
                </button>
                <div role="status" aria-live="polite" aria-atomic="true" className="text-break">
                    {result.message}
                </div>
            </div>
        </section>
    );
}

export default PushDiagnosticPanel;