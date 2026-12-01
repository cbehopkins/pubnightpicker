// @vitest-environment jsdom

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestMock, streamOptions } = vi.hoisted(() => ({
    requestMock: vi.fn(),
    streamOptions: [],
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {
        constructor(code, message, details = {}) { super(message); this.code = code; this.status = details.status; }
    },
    requestLastOrders: requestMock,
    streamLastOrders: (path, options) => { streamOptions.push({ path, options }); return Promise.resolve(); },
}));
vi.mock("../../hooks/useUsers", () => ({ default: () => ({}) }));
vi.mock("../../hooks/useRole", () => ({ default: () => true }));
vi.mock("./SendMessage", () => ({ default: () => null }));
vi.mock("./Message", () => ({
    default: ({ message, onDeleted }) => (
        <div>
            <span>{message.text}</span>
            <button type="button" onClick={() => onDeleted?.(message.id)}>Delete {message.id}</button>
        </div>
    ),
}));

import ChatBox from "./ChatBox";

beforeEach(() => {
    vi.clearAllMocks();
    streamOptions.length = 0;
});

describe("ChatBox deletion reconciliation", () => {
    it("does not restore an accepted deletion from a stale SSE snapshot", async () => {
        requestMock.mockResolvedValue({
            scope_type: "global",
            scope_id: "main",
            messages: [
                { id: "message-1", author_user_id: "owner-1", display_name: "Owner", text: "Delete me", created_at: "2026-12-01T10:00:00Z" },
                { id: "message-2", author_user_id: "other-1", display_name: "Other", text: "Keep me", created_at: "2026-12-01T11:00:00Z" },
            ],
            next_cursor: null,
        });
        render(<ChatBox scope={{ scopeType: "global", scopeId: "main" }} />);

        await waitFor(() => expect(streamOptions.length).toBe(1));
        fireEvent.click(await screen.findByRole("button", { name: "Delete message-1" }));
        await waitFor(() => expect(screen.queryByText("Delete me")).toBeNull());

        act(() => {
            streamOptions[0].options.onmessage({
                event: "chat_messages",
                data: JSON.stringify({
                    scope_type: "global",
                    scope_id: "main",
                    messages: [
                        { id: "message-1", author_user_id: "owner-1", display_name: "Owner", text: "Delete me", created_at: "2026-12-01T10:00:00Z" },
                        { id: "message-2", author_user_id: "other-1", display_name: "Other", text: "Keep me", created_at: "2026-12-01T11:00:00Z" },
                    ],
                    next_cursor: null,
                    cursor: "stale",
                }),
            });
        });

        expect(screen.queryByText("Delete me")).toBeNull();
        expect(screen.getByText("Keep me")).toBeTruthy();
    });

    it("isolates accepted deletion scope when the chat scope changes", async () => {
        requestMock.mockImplementation((path) => Promise.resolve(path.includes("/global/")
            ? { scope_type: "global", scope_id: "main", messages: [{ id: "message-1", author_user_id: "owner-1", display_name: "Owner", text: "Global message", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null }
            : { scope_type: "meet", scope_id: "meet-7", messages: [{ id: "message-1", author_user_id: "owner-1", display_name: "Owner", text: "Meet message", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null }));
        const { rerender } = render(<ChatBox scope={{ scopeType: "global", scopeId: "main" }} />);

        await waitFor(() => expect(streamOptions.length).toBe(1));
        fireEvent.click(await screen.findByRole("button", { name: "Delete message-1" }));

        rerender(<ChatBox scope={{ scopeType: "event", scopeId: "meet-7" }} />);
        await waitFor(() => expect(streamOptions.length).toBe(2));

        expect(screen.getByText("Meet message")).toBeTruthy();
    });
});
