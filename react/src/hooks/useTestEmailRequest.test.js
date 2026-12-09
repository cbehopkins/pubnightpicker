// @vitest-environment jsdom

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import useTestEmailRequest, { testEmailStorageKey } from "./useTestEmailRequest";

const { requestLastOrdersMock } = vi.hoisted(() => ({
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

describe("useTestEmailRequest", () => {
    beforeEach(() => {
        vi.useFakeTimers();
        window.sessionStorage.clear();
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({ status: "pending", request_id: "uuid-new" });
        vi.spyOn(crypto, "randomUUID").mockReturnValue("uuid-new");
    });

    afterEach(() => {
        vi.useRealTimers();
        vi.restoreAllMocks();
    });

    it("admits a stable UUID through Last Orders and ignores repeat clicks", async () => {
        const { result } = renderHook(() => useTestEmailRequest("u1"));

        await act(async () => {
            await result.current.sendTestEmail();
            await result.current.sendTestEmail();
        });

        expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(1, "api/diagnostics/email", {
            body: { request_id: "uuid-new" },
        });
        expect(window.sessionStorage.getItem(testEmailStorageKey("u1"))).toBe("uuid-new");
    });

    it("recovers a stable request ID after reload", async () => {
        window.sessionStorage.setItem(testEmailStorageKey("u1"), "uuid-old");
        requestLastOrdersMock.mockResolvedValue({ status: "accepted", request_id: "uuid-old" });

        const { result } = renderHook(() => useTestEmailRequest("u1"));
        await act(async () => { });

        expect(requestLastOrdersMock).toHaveBeenCalledWith("api/diagnostics/email/uuid-old", { method: "GET" });
        expect(result.current.status).toBe("accepted");
        expect(window.sessionStorage.getItem(testEmailStorageKey("u1"))).toBeNull();
    });

    it("times out without clearing the recovered request ID", () => {
        requestLastOrdersMock.mockImplementation(() => new Promise(() => { }));
        const { result } = renderHook(() => useTestEmailRequest("u1", 1000));

        act(() => {
            void result.current.sendTestEmail();
            vi.advanceTimersByTime(1000);
        });

        expect(result.current.status).toBe("timeout");
        expect(window.sessionStorage.getItem(testEmailStorageKey("u1"))).toBe("uuid-new");
    });

    it("reports unavailable when Last Orders cannot be reached", async () => {
        requestLastOrdersMock.mockRejectedValue({ code: "connection_error", status: 503 });
        const { result } = renderHook(() => useTestEmailRequest("u1"));

        await act(async () => {
            await result.current.sendTestEmail();
        });

        expect(result.current.status).toBe("unavailable");
    });
});
