// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import useRoles, { useAllRoles } from "./useRoles";

const { streamLastOrdersMock, requestLastOrdersMock } = vi.hoisted(() => ({
    streamLastOrdersMock: vi.fn(),
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
    streamLastOrders: streamLastOrdersMock,
    requestLastOrders: requestLastOrdersMock,
}));

const completePermissions = {
    admin: false,
    canChat: true,
    canVote: false,
    canAddPubToPoll: false,
    canCreatePoll: false,
    canCompletePoll: false,
    canManagePubs: false,
    canShowVoters: false,
    canDeleteAnyMessage: false,
};

describe("useRoles", () => {
    let streams;

    beforeEach(() => {
        streams = [];
        streamLastOrdersMock.mockReset();
        requestLastOrdersMock.mockReset();
        streamLastOrdersMock.mockImplementation((_path, options) => {
            streams.push(options);
            return new Promise(() => {});
        });
    });

    afterEach(() => {
        vi.restoreAllMocks();
    });

    it("clears permissions while disconnected and restores them from a complete snapshot", () => {
        const errorHandler = vi.fn();
        const { result } = renderHook(() => useRoles({ uid: "caller-1" }, false, errorHandler));
        expect(result.current).toMatchObject({ roles: {}, status: "loading" });
        expect(streamLastOrdersMock).toHaveBeenCalledWith("/api/permissions/stream", expect.any(Object));

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current).toMatchObject({ roles: completePermissions, status: "ready" });

        act(() => streams[0].onerror(new Error("connection lost")));
        expect(result.current).toMatchObject({ roles: {}, status: "stale" });
        expect(errorHandler).toHaveBeenLastCalledWith(expect.objectContaining({ code: "permission_stream_unavailable" }));

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current).toMatchObject({ roles: completePermissions, status: "ready" });
        expect(errorHandler).toHaveBeenLastCalledWith(null);

        act(() => streams[0].onmessage({ event: "view_reset", data: "{}" }));
        expect(result.current).toMatchObject({ roles: {}, status: "stale" });

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current).toMatchObject({ roles: completePermissions, status: "ready" });
    });

    it("withholds permissions while hidden and waits for a complete snapshot after return", () => {
        const { result } = renderHook(() => useRoles({ uid: "caller-1" }, false));

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current.status).toBe("ready");

        Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" });
        act(() => document.dispatchEvent(new Event("visibilitychange")));
        expect(result.current).toMatchObject({ roles: {}, status: "loading" });

        Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
        act(() => document.dispatchEvent(new Event("visibilitychange")));
        expect(result.current).toMatchObject({ roles: {}, status: "loading" });

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current).toMatchObject({ roles: completePermissions, status: "ready" });
    });

    it("ignores late snapshots from a previous signed-in user", () => {
        const { result, rerender } = renderHook(({ uid }) => useRoles({ uid }, false), {
            initialProps: { uid: "caller-1" },
        });

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        rerender({ uid: "caller-2" });

        expect(streams).toHaveLength(2);
        expect(result.current).toMatchObject({ roles: {}, status: "loading" });
        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: { ...completePermissions, admin: true } }),
        }));
        expect(result.current).toMatchObject({ roles: {}, status: "loading" });

        act(() => streams[1].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: completePermissions }),
        }));
        expect(result.current).toMatchObject({ roles: completePermissions, status: "ready" });
    });

    it("fails closed on a malformed or partial snapshot", () => {
        const { result } = renderHook(() => useRoles({ uid: "caller-1" }, false));

        act(() => streams[0].onmessage({
            event: "permissions",
            data: JSON.stringify({ permissions: { admin: true, canChat: "true" } }),
        }));

        expect(result.current).toMatchObject({ roles: {}, status: "stale" });
    });

    it("loads explicit grants and changes them through the administrator API", async () => {
        requestLastOrdersMock.mockResolvedValue({
            grants: { admin: { "admin-1": true }, canChat: { "member-1": true } },
        });
        const { result } = renderHook(() => useAllRoles());

        await waitFor(() => expect(result.current.loading).toBe(false));
        expect(result.current.roles).toEqual({
            admin: { "admin-1": true },
            canChat: { "member-1": true },
        });

        await act(async () => {
            await result.current.setRoleGrant("canChat", "member-1", false);
        });

        expect(requestLastOrdersMock).toHaveBeenLastCalledWith(
            "/api/admin/roles/canChat/members/member-1",
            { method: "DELETE" },
        );
        expect(result.current.roles.canChat).toEqual({});
    });
});
