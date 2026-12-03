// @vitest-environment jsdom

import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
    auth: { currentUser: null },
    dispatch: vi.fn(),
    requestLastOrders: vi.fn(),
}));

vi.mock("../firebase", () => ({ auth: mocks.auth }));
vi.mock("react-firebase-hooks/auth", () => ({
    useAuthState: () => [mocks.auth.currentUser, false],
}));
vi.mock("react-redux", () => ({ useDispatch: () => mocks.dispatch }));
vi.mock("../utils/lastOrdersApi", () => ({
    requestLastOrders: mocks.requestLastOrders,
}));
vi.mock("../utils/notify", () => ({ notifyError: vi.fn() }));

import useSelf from "./useSelf";
import { authAdded } from "../store/authSlice";

describe("useSelf profile hydration", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        mocks.auth.currentUser = {
            uid: "user-1",
            displayName: "Auth Name",
            email: "user@example.com",
            photoURL: "https://provider.example/avatar.png",
            providerData: [{ providerId: "google.com" }],
        };
    });

    it("uses Auth as fallback, then hydrates the signed-in public profile from the API", async () => {
        mocks.requestLastOrders.mockResolvedValue({
            name: "Public preferred name",
            photoUrl: "https://public.example/avatar.png",
            customPhotoUrl: "https://public.example/custom.png",
            votesVisible: false,
        });

        renderHook(() => useSelf());

        expect(mocks.dispatch).toHaveBeenCalledWith(authAdded({
            uid: "user-1",
            name: "Auth Name",
            email: "user@example.com",
            photoUrl: "https://provider.example/avatar.png",
            providerPhotoUrl: "https://provider.example/avatar.png",
            customPhotoUrl: null,
        }));

        await waitFor(() => {
            expect(mocks.requestLastOrders).toHaveBeenCalledWith(
                "/api/users/user-1/public-profile",
                { method: "GET" },
            );
            expect(mocks.dispatch).toHaveBeenLastCalledWith(authAdded({
                uid: "user-1",
                name: "Public preferred name",
                email: "user@example.com",
                photoUrl: "https://public.example/custom.png",
                providerPhotoUrl: "https://public.example/avatar.png",
                customPhotoUrl: "https://public.example/custom.png",
            }));
        });
    });

    it("keeps the Auth fallback when the public profile API fails", async () => {
        mocks.requestLastOrders.mockRejectedValue(new Error("offline"));

        renderHook(() => useSelf());

        await waitFor(() => {
            expect(mocks.requestLastOrders).toHaveBeenCalledTimes(1);
            expect(mocks.dispatch).toHaveBeenLastCalledWith(authAdded({
                uid: "user-1",
                name: "Auth Name",
                email: "user@example.com",
                photoUrl: "https://provider.example/avatar.png",
                providerPhotoUrl: "https://provider.example/avatar.png",
                customPhotoUrl: null,
            }));
        });
    });
});
