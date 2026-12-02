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
vi.mock("./SendMessage", () => ({ default: ({ onSent }) => <button onClick={onSent}>Send message</button> }));
vi.mock("./Message", () => ({
    default: ({ message, onDeleted }) => (
        <div>
            <span>{message.text}</span>
            <button type="button" onClick={() => onDeleted?.(message.id)}>Delete {message.id}</button>
        </div>
    ),
}));

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import ChatBox from "./ChatBox";

beforeEach(() => {
    vi.clearAllMocks();
    streamOptions.length = 0;
    canChat.value = true;
});

describe("ChatBox — live API snapshots", () => {
    it("opens at the newest message and places older-history controls above messages", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", text: "newest", created_at: "2026-12-01T10:00:00Z" }], next_cursor: "older" });
        render(<ChatBox />);
        const wrapper = screen.getByRole("region", { name: "Chat messages" });
        Object.defineProperty(wrapper, "scrollHeight", { configurable: true, value: 1000 });

        await waitFor(() => expect(screen.getByText("newest")).toBeInTheDocument());

        expect(wrapper.scrollTop).toBe(1000);
        expect(screen.getByRole("button", { name: "Load older messages" }).compareDocumentPosition(screen.getByText("newest")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it("preserves the visible position when older messages are prepended", async () => {
        let resolveHistory;
        requestMock.mockImplementation((_path, options) => options?.query?.cursor
            ? new Promise((resolve) => { resolveHistory = resolve; })
            : Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m2", text: "newest", created_at: "2026-12-01T10:00:00Z" }], next_cursor: "older" }));
        render(<ChatBox />);
        const wrapper = screen.getByRole("region", { name: "Chat messages" });
        Object.defineProperties(wrapper, {
            scrollHeight: { get: () => 1000 + (wrapper.textContent.includes("oldest") ? 500 : 0) + (wrapper.textContent.includes("Load older messages") ? 7 : 0) },
            clientHeight: { value: 300 },
        });
        await waitFor(() => expect(screen.getByText("newest")).toBeInTheDocument());
        wrapper.scrollTop = 20;
        fireEvent.scroll(wrapper);

        fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));
        await waitFor(() => expect(screen.getByText("Loading older messages...")).toBeInTheDocument());
        await act(async () => {
            resolveHistory({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", text: "oldest", created_at: "2026-12-01T09:00:00Z" }], next_cursor: null });
        });

        await waitFor(() => expect(screen.getByText("oldest")).toBeInTheDocument());
        expect(wrapper.scrollTop).toBe(513);
    });

    it("follows live messages only at the bottom, and follows a delayed sent message", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", text: "first", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });
        render(<ChatBox />);
        const wrapper = screen.getByRole("region", { name: "Chat messages" });
        Object.defineProperties(wrapper, {
            scrollHeight: { get: () => 1000 + (wrapper.textContent.includes("second") ? 200 : 0) + (wrapper.textContent.includes("third") ? 200 : 0) + (wrapper.textContent.includes("sent") ? 200 : 0) },
            clientHeight: { value: 300 },
        });
        await waitFor(() => expect(streamOptions.length).toBe(1));
        const publish = (messages, cursor) => act(() => {
            streamOptions[0].options.onmessage({ event: "chat_messages", data: JSON.stringify({ scope_type: "global", scope_id: "main", messages, cursor }) });
        });
        const first = { id: "m1", text: "first", created_at: "2026-12-01T10:00:00Z" };
        const second = { id: "m2", text: "second", created_at: "2026-12-01T11:00:00Z" };
        const third = { id: "m3", text: "third", created_at: "2026-12-01T12:00:00Z" };

        publish([first, second], "cursor-2");
        expect(wrapper.scrollTop).toBe(1200);

        wrapper.scrollTop = 10;
        fireEvent.scroll(wrapper);
        publish([first, second, third], "cursor-3");
        expect(wrapper.scrollTop).toBe(10);

        fireEvent.click(screen.getByRole("button", { name: "Send message" }));
        expect(wrapper.scrollTop).toBe(1400);
        publish([first, second, third, { id: "m4", text: "sent", created_at: "2026-12-01T13:00:00Z" }], "cursor-4");
        expect(wrapper.scrollTop).toBe(1600);
    });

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
        let recoveryCall = false;
        requestMock.mockImplementation(() => {
            if (!recoveryCall) {
                recoveryCall = true;
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", display_name: "Ann", text: "hello", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });
            }
            return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        });
        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        act(() => {
            streamOptions[0].options.onmessage({ event: "view_reset", data: "{}" });
        });

        await waitFor(() => expect(streamOptions.length).toBe(2));
        expect(screen.queryByText("hello")).not.toBeInTheDocument();
    });

    it("loads older global pages in chronology and reconciles duplicate IDs", async () => {
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m3", author_user_id: "u3", text: "newest", created_at: "2026-12-01T12:00:00Z" }], next_cursor: "cursor-older" });
            }
            if (options.query.cursor === "cursor-older") {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", text: "oldest", created_at: "2026-12-01T10:00:00Z" }, { id: "m2", author_user_id: "u2", text: "middle", created_at: "2026-12-01T11:00:00Z" }], next_cursor: null });
            }
            return Promise.reject({ code: "invalid_cursor", message: "Invalid cursor" });
        });

        render(<ChatBox />);
        await waitFor(() => expect(screen.getByText("newest")).toBeInTheDocument());
        fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));

        await waitFor(() => expect(screen.getByText("oldest")).toBeInTheDocument());
        expect(screen.getByText("middle")).toBeInTheDocument();
        expect(requestMock).toHaveBeenCalledWith("/api/chat/global/main/messages", expect.objectContaining({ query: { cursor: "cursor-older" } }));
        expect(screen.getByText("No older messages.")).toBeInTheDocument();

        const rendered = screen.getAllByText(/oldest|middle|newest/).map((element) => element.textContent);
        expect(rendered).toEqual(["oldest", "middle", "newest"]);
    });

    it("loads older Meet history and ignores an older page from another scope", async () => {
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) return Promise.resolve({ scope_type: "meet", scope_id: "poll-8", messages: [{ id: "m5", author_user_id: "u5", text: "meet live", created_at: "2026-12-01T12:00:00Z" }], next_cursor: "meet-page-2" });
            return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "wrong", text: "wrong scope" }], next_cursor: null });
        });

        render(<ChatBox scope={{ scopeType: "meet", scopeId: "poll-8" }} />);
        await waitFor(() => expect(screen.getByText("meet live")).toBeInTheDocument());
        fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));

        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("not for the requested scope"));
        expect(screen.queryByText("wrong scope")).not.toBeInTheDocument();
    });

    it("shows an empty exhausted state and recovers from a pagination failure", async () => {
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
            return Promise.reject({ code: "chat_unavailable", message: "Unable to load older messages." });
        });

        render(<ChatBox />);
        await waitFor(() => expect(screen.getByText("No messages yet.")).toBeInTheDocument());
        expect(screen.getByText("No older messages.")).toBeInTheDocument();
    });

    it("preserves a displaced newest message and reconciles it by ID with live arrivals", async () => {
        requestMock.mockResolvedValue({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "u1", text: "old boundary", created_at: "2026-12-01T10:00:00Z" }, { id: "m2", author_user_id: "u2", text: "live boundary", created_at: "2026-12-01T11:00:00Z" }], next_cursor: "older" });
        render(<ChatBox />);
        await waitFor(() => expect(screen.getByText("live boundary")).toBeInTheDocument());

        act(() => {
            streamOptions[0].options.onmessage({ event: "chat_messages", id: "cursor-new", data: JSON.stringify({ scope_type: "global", scope_id: "main", messages: [{ id: "m2", author_user_id: "u2", text: "live boundary", created_at: "2026-12-01T11:00:00Z" }, { id: "m3", author_user_id: "u3", text: "new live", created_at: "2026-12-01T12:00:00Z" }], next_cursor: null, cursor: "cursor-new" }) });
        });

        await waitFor(() => expect(screen.getByText("new live")).toBeInTheDocument());
        expect(screen.getByText("old boundary")).toBeInTheDocument();
        expect(screen.getAllByText("live boundary")).toHaveLength(1);
    });

    it("refreshes loaded history after the current user deletes a message", async () => {
        let refreshCalls = 0;
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) {
                refreshCalls += 1;
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m2", author_user_id: "u2", text: refreshCalls > 1 ? "deleted newest" : "newest", created_at: "2026-12-01T12:00:00Z" }], next_cursor: "older-cursor" });
            }
            if (options.query.cursor === "older-cursor") {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m1", author_user_id: "me", text: "own old message", created_at: "2026-12-01T10:00:00Z" }], next_cursor: null });
            }
            return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [], next_cursor: null });
        });

        render(<ChatBox />);
        await waitFor(() => expect(screen.getByText("newest")).toBeInTheDocument());
        fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));
        await waitFor(() => expect(screen.getByText("own old message")).toBeInTheDocument());

        fireEvent.click(screen.getByRole("button", { name: "Delete m1" }));

        await waitFor(() => expect(screen.queryByText("own old message")).not.toBeInTheDocument());
        expect(requestMock).toHaveBeenCalledWith("/api/chat/global/main/messages", expect.objectContaining({ query: { cursor: "older-cursor" } }));
    });

    it("bounds automatic refresh of loaded history to five pages and keeps the remainder unreconciled", async () => {
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m-new", text: "newest" }], next_cursor: "cursor-1" });
            }
            const pageNumber = Number(options.query.cursor.replace("cursor-", ""));
            if (pageNumber <= 5) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: `m-${pageNumber}`, text: `loaded ${pageNumber}` }], next_cursor: `cursor-${pageNumber + 1}` });
            }
            return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: `m-${pageNumber}`, text: `unexpected ${pageNumber}` }], next_cursor: null });
        });

        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));

        for (let pageNumber = 1; pageNumber <= 6; pageNumber += 1) {
            await waitFor(() => expect(screen.getByRole("button", { name: "Load older messages" })).toBeInTheDocument());
            fireEvent.click(screen.getByRole("button", { name: "Load older messages" }));
            await waitFor(() => expect(requestMock).toHaveBeenCalledWith("/api/chat/global/main/messages", expect.objectContaining({ query: { cursor: `cursor-${pageNumber}` } })));
        }

        const callsBeforeRefresh = requestMock.mock.calls.length;
        fireEvent.click(screen.getByRole("button", { name: "Delete m-new" }));

        await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Unreconciled older history"));
        expect(requestMock.mock.calls.length - callsBeforeRefresh).toBe(5);
    });

    it("keeps history beyond the five-page recovery limit visibly unreconciled", async () => {
        requestMock.mockImplementation((_path, options) => {
            if (!options?.query?.cursor) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m100", author_user_id: "u1", text: "newest", created_at: "2026-12-01T12:00:00Z" }], next_cursor: "cursor-1" });
            }
            const pageNumber = Number(options.query.cursor.replace("cursor-", ""));
            if (pageNumber <= 5) {
                return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: `m${pageNumber}`, author_user_id: "u1", text: `page ${pageNumber}`, created_at: `2026-12-01T11:0${pageNumber}:00Z` }], next_cursor: pageNumber === 5 ? "cursor-6" : `cursor-${pageNumber + 1}` });
            }
            return Promise.resolve({ scope_type: "global", scope_id: "main", messages: [{ id: "m-old", text: "older unreconciled" }], next_cursor: null });
        });

        render(<ChatBox />);
        await waitFor(() => expect(streamOptions.length).toBe(1));
        act(() => {
            streamOptions[0].options.onmessage({ event: "view_reset", data: "{}" });
        });

        await waitFor(() => expect(screen.getByText("newest")).toBeInTheDocument());
        expect(screen.getByRole("status")).toHaveTextContent("Unreconciled older history");
        expect(screen.queryByText("No older messages.")).not.toBeInTheDocument();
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
