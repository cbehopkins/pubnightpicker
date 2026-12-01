// @vitest-environment jsdom

import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { onSnapshotMock, snapshotCallback, queryMock, collectionMock, orderByMock, limitMock, whereMock } = vi.hoisted(() => {
    const callback = { current: null };
    return {
        onSnapshotMock: vi.fn(),
        snapshotCallback: callback,
        queryMock: vi.fn((...args) => ({ _args: args })),
        collectionMock: vi.fn((db, name) => ({ _col: name })),
        orderByMock: vi.fn((field, dir) => ({ _orderBy: [field, dir] })),
        limitMock: vi.fn((n) => ({ _limit: n })),
        whereMock: vi.fn((field, op, val) => ({ _where: [field, op, val] })),
    };
});

vi.mock("firebase/firestore", () => ({
    query: queryMock,
    collection: collectionMock,
    orderBy: orderByMock,
    limit: limitMock,
    where: whereMock,
    onSnapshot: (queryValue, callback) => {
        snapshotCallback.current = callback;
        onSnapshotMock(queryValue, callback);
        return () => {};
    },
}));

vi.mock("../../firebase", () => ({ db: {} }));
vi.mock("../../hooks/useUsers", () => ({ default: () => ({}) }));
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
    snapshotCallback.current = null;
});

describe("ChatBox deletion reconciliation", () => {
    it("does not restore an accepted deletion from a stale subscription snapshot", async () => {
        render(<ChatBox scope={{ scopeType: "global", scopeId: "main" }} />);

        snapshotCallback.current({
            forEach: (visitor) => {
                visitor({ id: "message-1", data: () => ({ uid: "owner-1", name: "Owner", text: "Delete me", createdAt: 1 }) });
                visitor({ id: "message-2", data: () => ({ uid: "other-1", name: "Other", text: "Keep me", createdAt: 2 }) });
            },
        });

        fireEvent.click(await screen.findByRole("button", { name: "Delete message-1" }));
        await waitFor(() => expect(screen.queryByText("Delete me")).toBeNull());

        act(() => {
            snapshotCallback.current({
                forEach: (visitor) => {
                    visitor({ id: "message-1", data: () => ({ uid: "owner-1", name: "Owner", text: "Delete me", createdAt: 1 }) });
                    visitor({ id: "message-2", data: () => ({ uid: "other-1", name: "Other", text: "Keep me", createdAt: 2 }) });
                },
            });
        });

        expect(screen.queryByText("Delete me")).toBeNull();
        expect(screen.getByText("Keep me")).toBeTruthy();
    });

    it("isolates accepted deletion scope when the chat scope changes", async () => {
        const { rerender } = render(<ChatBox scope={{ scopeType: "global", scopeId: "main" }} />);

        act(() => {
            snapshotCallback.current({
                forEach: (visitor) => visitor({ id: "message-1", data: () => ({ uid: "owner-1", name: "Owner", text: "Global message", createdAt: 1 }) }),
            });
        });
        fireEvent.click(await screen.findByRole("button", { name: "Delete message-1" }));

        rerender(<ChatBox scope={{ scopeType: "event", scopeId: "meet-7" }} />);
        act(() => {
            snapshotCallback.current({
                forEach: (visitor) => visitor({ id: "message-1", data: () => ({ uid: "owner-1", name: "Owner", text: "Meet message", createdAt: 1 }) }),
            });
        });

        expect(screen.getByText("Meet message")).toBeTruthy();
    });
});
