// @vitest-environment jsdom

import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestMock, streamMock, canChat, streamOptions } = vi.hoisted(() => ({
    requestMock: vi.fn(),
    streamMock: vi.fn(() => Promise.resolve()),
    canChat: { value: true },
    streamOptions: [],
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {
        constructor(code, message, details = {}) { super(message); this.code = code; this.status = details.status; }
    },
    requestLastOrders: requestMock,
    streamLastOrders: (path, options) => { streamOptions.push({ path, options }); return streamMock(path, options); },
}));
vi.mock("../../hooks/useUsers", () => ({ default: () => ({}) }));
vi.mock("../../hooks/useRole", () => ({ default: () => canChat.value }));
vi.mock("./SendMessage", () => ({ default: () => null }));
vi.mock("./Message", () => ({ default: ({ message }) => <div>{message.text}</div> }));

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import ChatBox from "./ChatBox";

beforeEach(() => {
    vi.clearAllMocks();
    streamOptions.length = 0;
    canChat.value = true;
});

describe("ChatBox — live API snapshots", () => {
    it("loads and renders an explicit global newest page", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "hello", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });

        render(<ChatBox />);
        expect(screen.getByRole("status")).toHaveTextContent("Loading chat...");

        await waitFor(() => expect(screen.getByText("hello")).toBeInTheDocument());
        expect(requestMock).toHaveBeenCalledWith("/api/chat/global/main/messages", expect.objectContaining({ method: "GET" }));
        expect(streamOptions[0].path).toBe("/api/chat/global/main/stream");
    });

    it("renders meet scope and replaces the view with SSE snapshots", async () => {
        requestMock.mockResolvedValue({ scope_type: "meet", scope_id: "poll-1", messages: [], next_cursor: null });
        render(<ChatBox scope={{ scopeType: "meet", scopeId: "poll-1" }} />);

        await waitFor(() => expect(screen.getByText("No messages yet.")).toBeInTheDocument());
        await waitFor(() => expect(streamOptions.length).toBe(1));
        streamOptions[0].options.onmessage({ event: "chat_messages", data: JSON.stringify({ scope_type: "meet", scope_id: "poll-1", messages: [{ id: "m2", author_user_id: "u2", display_name: "Bob", text: "live", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null, cursor: "cursor-2" }) });

        await waitFor(() => expect(screen.getByText("live")).toBeInTheDocument());
    });

    it("ignores a snapshot from another scope", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        streamOptions[0].options.onmessage({ event: "chat_messages", data: JSON.stringify({ scope_type: "meet", scope_id: "poll-9", messages: [{ id: "wrong", author_user_id: "u9", display_name: "Wrong", text: "wrong scope", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null, cursor: "wrong" }) });

        expect(screen.queryByText("wrong scope")).not.toBeInTheDocument();
    });

    it("rejects a live snapshot without a stream cursor", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({
                event: "chat_messages",
                data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", text: "invalid" }], next_cursor: null }),
            });
        });

        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("invalid chat snapshot"));
    });

    it("rejects a mismatched live event and payload cursor", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({
                id: "event-cursor",
                event: "chat_messages",
                data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null, cursor: "payload-cursor" }),
            });
        });

        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("invalid chat snapshot"));
    });

    it("changes scope and cancels the previous stream", async () => {
        requestMock.mockImplementation((_path) => Promise.resolve(_path.includes("/global/")
            ? { scope_type: "global", scope_id: "main", messages: [], next_cursor: null }
            : { scope_type: "meet", scope_id: "poll-2", messages: [], next_cursor: null }));
        const { rerender, unmount } = render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        rerender(<ChatBox scope={{ scopeType: "meet", scopeId: "poll-2" }} />);
        await waitFor(() => expect(streamOptions.length).toBe(2));
        unmount();

        expect(streamOptions[0].options.signal.aborted).toBe(true);
    });

    it("shows permission loss when chat permission is revoked", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "hello", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            expect(() => streamOptions[0].options.onerror({ code: "forbidden", message: "Forbidden" })).toThrow("Forbidden");
        });
        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("permission"));
    });

    it("shows unavailable after a live snapshot, then a stream failure", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({
                event: "chat_messages",
                data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "live" }], next_cursor: null, cursor: "cursor-1" }),
            });
        });
        await waitFor(() => expect(screen.getByText("live")).toBeInTheDocument());

        act(() => {
            expect(streamOptions[0].options.onerror({ code: "chat_unavailable", message: "Unavailable" })).toBe(5000);
        });
        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("temporarily unavailable"));
    });

    it("does not render or start a stream without canChat", async () => {
        canChat.value = false;
        render(<ChatBox />);

        expect(screen.getByRole("alert")).toHaveTextContent("permission");
        expect(requestMock).not.toHaveBeenCalled();
        expect(streamOptions).toHaveLength(0);
    });

    it("clears and reconnects after view_reset", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "hello", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({ event: "view_reset", data: "{}" });
        });

        await waitFor(() => expect(streamOptions.length).toBe(2));
        expect(screen.queryByText("hello")).not.toBeInTheDocument();
    });

    it("reconciles more than 50 arrivals without duplicates", async () => {
        const original = [{ id: "old", author_user_id: "u1", display_name: "Ann", text: "old", created_at: "2026-12-01T09:00:00Z" }];
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: original, next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        const arrivals = Array.from({ length: 51 }, (_, index) => ({
            id: `m${index}`,
            author_user_id: "u2",
            display_name: "Bob",
            text: `arrival-${index}`,
            created_at: `2026-12-01T${String(10 + Math.floor(index / 60)).padStart(2, "0")}:${String(index % 60).padStart(2, "0")}:00Z`,
        }));
        act(() => {
            streamOptions[0].options.onmessage({
                event: "chat_messages",
                id: "cursor-51",
                data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [...original, ...arrivals], next_cursor: null, cursor: "cursor-51" }),
            });
        });

        await waitFor(() => expect(screen.getByText("arrival-50")).toBeInTheDocument());
        expect(screen.getAllByText(/arrival-/)).toHaveLength(51);
        expect(screen.queryAllByText("old")).toHaveLength(1);
    });

    it("backs off after five missing pages and keeps a visible unreconciled range", async () => {
        requestMock.mockImplementation((path) => {
            if (!path.includes("cursor=")) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "newest", author_user_id: "u1", display_name: "Ann", text: "newest", created_at: "2026-12-01T12:00:00Z" }], next_cursor: "page-1" });
            }
            const pageNumber = Number(new URL(`http://local${path}`).searchParams.get("cursor").replace("page-", ""));
            return Promise.resolve({
                scope_type: "global",
                scope_id: "main",
                messages: [{ id: `old-${pageNumber}`, author_user_id: "u1", display_name: "Ann", text: `old-${pageNumber}`, created_at: `2026-12-01T11:${String(pageNumber).padStart(2, "0")}:00Z` }],
                next_cursor: pageNumber < 6 ? `page-${pageNumber + 1}` : null,
            });
        });
        render(<ChatBox />);

        await waitFor(() => expect(screen.getByText("Older messages remain unreconciled. Load more to join this range.")).toBeInTheDocument(), { timeout: 2000 });
        expect(screen.getByRole("button", { name: "Load older messages" })).toBeInTheDocument();
        expect(requestMock.mock.calls.filter(([path]) => path.includes("cursor=")).length).toBe(5);

        fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));
        await waitFor(() => expect(requestMock.mock.calls.filter(([path]) => path.includes("cursor=")).length).toBe(6));
    });

    it("refreshes history after reconnect when replacement snapshots move the boundary", async () => {
        requestMock
            .mockResolvedValueOnce({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "oldest", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null })
            .mockResolvedValueOnce({ scope_type: "global", scope_id: "main", messages: [{ id: "m2", author_user_id: "u2", display_name: "Bob", text: "refreshed", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            expect(streamOptions[0].options.onerror({ code: "chat_unavailable", message: "Unavailable" })).toBe(5000);
            streamOptions[0].options.onmessage({ event: "chat_messages", id: "cursor-2", data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [{ id: "m2", author_user_id: "u2", display_name: "Bob", text: "refreshed", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null, cursor: "cursor-2" }) });
        });

        await waitFor(() => expect(requestMock).toHaveBeenCalledTimes(2));
        expect(screen.getByText("refreshed")).toBeInTheDocument();
    });

    it("refreshes history on reconnect and ignores repeated live snapshots", async () => {
        const newest = [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "one", created_at: "2026-12-01T10:00:00Z" }];
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: newest, next_cursor: null });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({ event: "chat_messages", id: "cursor-1", data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: newest, next_cursor: null, cursor: "cursor-1" }) });
            streamOptions[0].options.onmessage({ event: "chat_messages", id: "cursor-1", data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: newest, next_cursor: null, cursor: "cursor-1" }) });
            expect(streamOptions[0].options.onerror({ code: "chat_unavailable", message: "Unavailable" })).toBe(5000);
        });

        await waitFor(() => expect(requestMock).toHaveBeenCalledTimes(1));
        expect(screen.getByText("one")).toBeInTheDocument();
    });

    it("shows capacity and unavailable states", async () => {
        requestMock.mockRejectedValue({ code: "chat_capacity_exhausted", message: "Chat is at capacity." });
        render(<ChatBox />);

        await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("capacity"));

        requestMock.mockRejectedValue({ code: "chat_unavailable", message: "Chat is unavailable." });
        const { rerender } = render(<ChatBox scope={{ scopeType: "meet", scopeId: "poll-3" }} />);
        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("unavailable"));
        rerender(<ChatBox scope={{ scopeType: "meet", scopeId: "poll-3" }} />);
    });
});
