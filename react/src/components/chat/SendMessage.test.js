// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestLastOrdersMock, useOnlineStatusMock } = vi.hoisted(() => ({
    requestLastOrdersMock: vi.fn(),
    useOnlineStatusMock: vi.fn(() => ({ isOnline: true })),
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
    LastOrdersApiError: class LastOrdersApiError extends Error {
        constructor(code, message) {
            super(message);
            this.code = code;
        }
    },
}));
vi.mock("../../hooks/useOnlineStatus", () => ({ default: useOnlineStatusMock }));
vi.mock("../../hooks/useUsers", () => ({ default: () => ({}) }));
vi.mock("react-redux", () => ({ useSelector: vi.fn((selector) => selector({ auth: { name: "Chris", uid: "user-1" } })) }));

import SendMessage from "./SendMessage";

const renderSendMessage = (scope) => {
    const scroll = { current: { scrollIntoView: vi.fn() } };
    render(<SendMessage scroll={scroll} scope={scope} />);
};

beforeEach(() => {
    vi.clearAllMocks();
    useOnlineStatusMock.mockReturnValue({ isOnline: true });
    requestLastOrdersMock.mockResolvedValue({ id: "message-1", text: "Hello" });
});

describe("SendMessage", () => {
    it("notifies the chat after a successful send instead of scheduling a scroll", async () => {
        const onSent = vi.fn();
        const scroll = { current: { scrollIntoView: vi.fn() } };
        render(<SendMessage scroll={scroll} onSent={onSent} />);

        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Hello" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(onSent).toHaveBeenCalledOnce());
        expect(scroll.current.scrollIntoView).not.toHaveBeenCalled();
    });

    it("posts global and Meet scopes explicitly through Last Orders", async () => {
        const { rerender } = render(<SendMessage scroll={{ current: null }} scope={{ scopeType: "global", scopeId: "main" }} />);
        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Hello global" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/chat/global/main/messages", {
            method: "POST",
            body: { text: "Hello global" },
        }));

        rerender(<SendMessage scroll={{ current: null }} scope={{ scopeType: "meet", scopeId: "meet-42" }} />);
        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Hello Meet" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/chat/meet/meet-42/messages", {
            method: "POST",
            body: { text: "Hello Meet" },
        }));
    });

    it("rejects blank and whitespace-only text", () => {
        renderSendMessage({ scopeType: "global", scopeId: "main" });
        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "   " } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        expect(requestLastOrdersMock).not.toHaveBeenCalled();
        expect(screen.getByRole("alert").textContent).toContain("Enter valid message");
    });

    it("translates a legacy event scope to the public Meet scope", async () => {
        renderSendMessage({ scopeType: "event", scopeId: "meet-legacy" });
        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Legacy Meet" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/chat/meet/meet-legacy/messages", {
            method: "POST",
            body: { text: "Legacy Meet" },
        }));
    });

    it("presents the UTF-8 byte limit and rejects text over 4096 bytes", () => {
        renderSendMessage({ scopeType: "global", scopeId: "main" });
        const input = screen.getByLabelText("Chat message");

        fireEvent.change(input, { target: { value: "é".repeat(2049) } });
        expect(screen.getByText("4098 / 4096 bytes")).toBeTruthy();
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        expect(requestLastOrdersMock).not.toHaveBeenCalled();
        expect(screen.getByRole("alert").textContent).toContain("4096 bytes");
    });

    it("shows pending and clears the draft after success", async () => {
        let resolvePost;
        requestLastOrdersMock.mockImplementation(() => new Promise((resolve) => { resolvePost = resolve; }));
        renderSendMessage({ scopeType: "global", scopeId: "main" });

        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Sending" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        expect(screen.getByRole("button", { name: "Sending" })).toBeDisabled();
        resolvePost({ id: "message-1" });

        await waitFor(() => expect(screen.getByLabelText("Chat message").value).toBe(""));
    });

    it("shows offline state and prevents posting", () => {
        useOnlineStatusMock.mockReturnValue({ isOnline: false });
        renderSendMessage({ scopeType: "global", scopeId: "main" });

        expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
        expect(screen.getByRole("alert").textContent).toContain("offline");
    });

    it("shows a definite failure and preserves the draft", async () => {
        requestLastOrdersMock.mockRejectedValue({ code: "backend_error", message: "Chat is unavailable." });
        renderSendMessage({ scopeType: "global", scopeId: "main" });

        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Keep this" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("Chat is unavailable"));
        expect(screen.getByLabelText("Chat message").value).toBe("Keep this");
    });

    it("reports uncertain server outcomes and never retries automatically", async () => {
        requestLastOrdersMock.mockRejectedValue({ code: "backend_error", status: 503, message: "Chat is unavailable." });
        renderSendMessage({ scopeType: "meet", scopeId: "meet-42" });

        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Maybe sent by server" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("may have been sent"));
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
        expect(screen.getByLabelText("Chat message").value).toBe("Maybe sent by server");
    });

    it("reports uncertain connection outcomes and never retries automatically", async () => {
        requestLastOrdersMock.mockRejectedValue({ code: "connection_error", message: "Unable to connect to Last Orders." });
        renderSendMessage({ scopeType: "meet", scopeId: "meet-42" });

        fireEvent.change(screen.getByLabelText("Chat message"), { target: { value: "Maybe sent" } });
        fireEvent.click(screen.getByRole("button", { name: "Send" }));

        await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("may have been sent"));
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
        expect(screen.getByLabelText("Chat message").value).toBe("Maybe sent");
    });
});
