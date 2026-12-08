// @vitest-environment jsdom

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const {
    authMock,
    downloadExportMock,
    navigateMock,
    notifyErrorMock,
    notifyInfoMock,
    reauthenticateGoogleMock,
    reauthenticatePasswordMock,
    requestLastOrdersMock,
    signOutMock,
} = vi.hoisted(() => ({
    authMock: { currentUser: null },
    downloadExportMock: vi.fn(),
    navigateMock: vi.fn(),
    notifyErrorMock: vi.fn(),
    notifyInfoMock: vi.fn(),
    reauthenticateGoogleMock: vi.fn(),
    reauthenticatePasswordMock: vi.fn(),
    requestLastOrdersMock: vi.fn(),
    signOutMock: vi.fn(),
}));

vi.mock("firebase/auth", () => ({ getAuth: () => authMock }));
vi.mock("react-redux", () => ({
    useSelector: (select) => select({ auth: { uid: "owner", email: "owner@example.com" } }),
}));
vi.mock("react-router-dom", () => ({ useNavigate: () => navigateMock }));
vi.mock("../firebase", () => ({
    reauthenticateGoogleUser: reauthenticateGoogleMock,
    reauthenticatePasswordUser: reauthenticatePasswordMock,
    signOutCurrentUser: signOutMock,
}));
vi.mock("../utils/lastOrdersApi", () => ({ requestLastOrders: requestLastOrdersMock }));
vi.mock("../utils/notify", () => ({ notifyError: notifyErrorMock, notifyInfo: notifyInfoMock }));
vi.mock("../utils/userDataExport", () => ({ downloadCurrentUserDataExport: downloadExportMock }));

import useDeleteMyAccount from "./useDeleteMyAccount";

describe("useDeleteMyAccount", () => {
    beforeEach(() => {
        vi.useFakeTimers();
        sessionStorage.clear();
        authMock.currentUser = { providerData: [{ providerId: "google.com" }] };
        navigateMock.mockReset();
        notifyErrorMock.mockReset();
        notifyInfoMock.mockReset();
        reauthenticateGoogleMock.mockReset();
        reauthenticateGoogleMock.mockResolvedValue({ ok: true });
        reauthenticatePasswordMock.mockReset();
        reauthenticatePasswordMock.mockResolvedValue({ ok: true });
        requestLastOrdersMock.mockReset();
        signOutMock.mockReset();
        signOutMock.mockResolvedValue({ ok: true });
    });

    it("reauthenticates with Google, stays pending, then signs out only after auth_deleted", async () => {
        requestLastOrdersMock
            .mockResolvedValueOnce({ request_id: "request-1", status: "pending" })
            .mockResolvedValueOnce({ status: "pending" })
            .mockResolvedValueOnce({ status: "auth_deleted" });
        const { result, unmount } = renderHook(() => useDeleteMyAccount());

        act(() => {
            result.current.requestDelete();
            result.current.confirmDeleteStepOne();
        });
        await act(async () => {
            await result.current.typedConfirmHandler(
                { preventDefault: vi.fn() },
                { current: { value: "owner@example.com" } },
            );
        });
        await act(async () => {
            await Promise.resolve();
        });

        expect(reauthenticateGoogleMock).toHaveBeenCalledTimes(1);
        expect(requestLastOrdersMock).toHaveBeenCalledWith("api/deletion-requests", {
            method: "POST",
            body: { target_uid: "owner" },
        });
        expect(signOutMock).not.toHaveBeenCalled();

        await act(async () => {
            await vi.advanceTimersByTimeAsync(3000);
        });
        expect(signOutMock).toHaveBeenCalledTimes(1);
        expect(navigateMock).toHaveBeenCalledWith("/");
        expect(notifyInfoMock).toHaveBeenCalledWith("Your account and app data were deleted.");
        unmount();
    });

    it("requires password reauthentication before submitting a password account", async () => {
        authMock.currentUser = { providerData: [{ providerId: "password" }] };
        requestLastOrdersMock.mockResolvedValue({ request_id: "request-2", status: "pending" });
        const { result, unmount } = renderHook(() => useDeleteMyAccount());

        act(() => {
            result.current.requestDelete();
            result.current.confirmDeleteStepOne();
        });
        await act(async () => {
            await result.current.typedConfirmHandler(
                { preventDefault: vi.fn() },
                { current: { value: "owner@example.com" } },
            );
        });
        expect(result.current.showReauth).toBe(true);
        expect(requestLastOrdersMock).not.toHaveBeenCalled();

        await act(async () => {
            await result.current.reauthenticateAndDelete(
                { preventDefault: vi.fn() },
                { current: { value: "secret" } },
            );
        });
        expect(reauthenticatePasswordMock).toHaveBeenCalledWith("secret");
        expect(requestLastOrdersMock).toHaveBeenCalledWith("api/deletion-requests", {
            method: "POST",
            body: { target_uid: "owner" },
        });
        unmount();
    });

    it("does not sign out or report completion for a terminal failure", async () => {
        requestLastOrdersMock
            .mockResolvedValueOnce({ request_id: "request-failed", status: "pending" })
            .mockResolvedValueOnce({ status: "auth_delete_failed" });
        const { result, unmount } = renderHook(() => useDeleteMyAccount());

        act(() => {
            result.current.requestDelete();
            result.current.confirmDeleteStepOne();
        });
        await act(async () => {
            await result.current.typedConfirmHandler(
                { preventDefault: vi.fn() },
                { current: { value: "owner@example.com" } },
            );
            await Promise.resolve();
        });

        expect(result.current.isDeleting).toBe(false);
        expect(result.current.errorString).toContain("auth_delete_failed");
        expect(signOutMock).not.toHaveBeenCalled();
        expect(navigateMock).not.toHaveBeenCalled();
        unmount();
    });
});
