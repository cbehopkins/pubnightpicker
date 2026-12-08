// @vitest-environment jsdom

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
    auth: { currentUser: { uid: "viewer" } },
    dispatch: vi.fn(),
    streamLastOrders: vi.fn(),
    streamOptions: null,
}));

vi.mock("../firebase", () => ({ auth: mocks.auth }));
vi.mock("react-firebase-hooks/auth", () => ({
    useAuthState: () => [mocks.auth.currentUser, false],
}));
vi.mock("react-redux", () => ({ useDispatch: () => mocks.dispatch }));
vi.mock("../utils/lastOrdersApi", () => ({ streamLastOrders: mocks.streamLastOrders }));

import { useUsersSource } from "./useUsers";
import { clearStore, clearUser, userAdded } from "../store/usersSlice";

describe("useUsersSource Last Orders directory", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        mocks.streamOptions = null;
        mocks.streamLastOrders.mockImplementation((_path, options) => {
            mocks.streamOptions = options;
            return new Promise(() => undefined);
        });
    });

    it("applies a complete snapshot, updates, and removals", () => {
        renderHook(() => useUsersSource());

        act(() => {
            mocks.streamOptions.onmessage({
                event: "snapshot",
                data: JSON.stringify({ users: [
                    {
                        uid: "user-1",
                        name: "User One",
                        photoUrl: "https://provider.example/avatar.png",
                        customPhotoUrl: "https://custom.example/avatar.png",
                        votesVisible: true,
                    },
                    {
                        uid: "user-2",
                        name: "User Two",
                        photoUrl: "https://provider.example/avatar.png",
                        customPhotoUrl: "",
                        votesVisible: true,
                    },
                ] }),
            });
            mocks.streamOptions.onmessage({
                event: "upsert",
                data: JSON.stringify({ uid: "user-1", name: "Updated", votesVisible: false }),
            });
            mocks.streamOptions.onmessage({ event: "remove", data: JSON.stringify({ uid: "user-2" }) });
        });

        expect(mocks.dispatch).toHaveBeenNthCalledWith(
            1,
            clearStore(),
        );
        expect(mocks.dispatch).toHaveBeenNthCalledWith(
            2,
            clearStore(),
        );
        expect(mocks.dispatch).toHaveBeenNthCalledWith(
            3,
            userAdded({
                uid: "user-1",
                name: "User One",
                photoUrl: "https://custom.example/avatar.png",
                votesVisible: true,
            }),
        );
        expect(mocks.dispatch).toHaveBeenNthCalledWith(
            4,
            userAdded({
                uid: "user-2",
                name: "User Two",
                photoUrl: "https://provider.example/avatar.png",
                votesVisible: true,
            }),
        );
        expect(mocks.dispatch).toHaveBeenNthCalledWith(
            5,
            userAdded({ uid: "user-1", name: "Updated", photoUrl: undefined, votesVisible: false }),
        );
        expect(mocks.dispatch).toHaveBeenNthCalledWith(6, clearUser({ uid: "user-2" }));
        expect(mocks.streamLastOrders).toHaveBeenCalledWith("/api/users/public-profiles/stream", expect.any(Object));
    });
});
