// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const requestLastOrdersMock = vi.hoisted(() => vi.fn());

vi.mock("../utils/lastOrdersApi", () => ({ requestLastOrders: requestLastOrdersMock }));

import useUserPrivateData from "./useUserPrivateData";

describe("useUserPrivateData", () => {
    beforeEach(() => {
        vi.clearAllMocks();
    });

    it("loads private fields through the authenticated API", async () => {
        requestLastOrdersMock.mockResolvedValue({ notificationEmailEnabled: true });
        const { result } = renderHook(() => useUserPrivateData("owner"));

        await waitFor(() => expect(result.current).toEqual({ notificationEmailEnabled: true }));
        expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/users/owner/private-profile", {
            method: "GET",
            signal: expect.any(AbortSignal),
        });
    });

    it("clears stale data and aborts the previous request when the owner changes", async () => {
        requestLastOrdersMock
            .mockResolvedValueOnce({ notificationEmail: "first@example.test" })
            .mockImplementationOnce(() => new Promise(() => undefined));
        const { result, rerender } = renderHook(({ userId }) => useUserPrivateData(userId), {
            initialProps: { userId: "first" },
        });
        await waitFor(() => expect(result.current).toEqual({ notificationEmail: "first@example.test" }));

        const firstSignal = requestLastOrdersMock.mock.calls[0][1].signal;
        await act(async () => rerender({ userId: "second" }));

        expect(firstSignal.aborted).toBe(true);
        expect(result.current).toBeNull();
        expect(requestLastOrdersMock).toHaveBeenLastCalledWith("/api/users/second/private-profile", {
            method: "GET",
            signal: expect.any(AbortSignal),
        });
    });

    it("keeps the profile unavailable after an API error", async () => {
        requestLastOrdersMock.mockRejectedValue(new Error("unavailable"));
        const consoleError = vi.spyOn(console, "error").mockImplementation(() => undefined);
        const { result } = renderHook(() => useUserPrivateData("owner"));

        await waitFor(() => expect(consoleError).toHaveBeenCalled());
        expect(result.current).toBeNull();
        consoleError.mockRestore();
    });

    it("does not request a profile without a user ID", () => {
        renderHook(() => useUserPrivateData(null));
        expect(requestLastOrdersMock).not.toHaveBeenCalled();
    });
});
