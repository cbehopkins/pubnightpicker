// @vitest-environment jsdom

import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestLastOrdersMock } = vi.hoisted(() => ({
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("./lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

import {
    clearPublicProfileCache,
    fetchPublicProfile,
    getCachedPublicProfile,
    refreshPublicProfile,
    selectPublicProfilePhotoUrl,
} from "./publicProfiles";

describe("publicProfiles", () => {
    beforeEach(() => {
        clearPublicProfileCache();
        requestLastOrdersMock.mockReset();
    });

    it("revalidates a UID instead of serving an indefinite cached profile", async () => {
        requestLastOrdersMock
            .mockResolvedValueOnce({ name: "Old Name", photoUrl: "https://example.test/old.png" })
            .mockResolvedValueOnce({ name: "New Name", customPhotoUrl: "https://example.test/new.png" });

        expect(await fetchPublicProfile("user-a")).toEqual({ name: "Old Name", photoUrl: "https://example.test/old.png" });
        expect(await fetchPublicProfile("user-a")).toEqual({ name: "New Name", customPhotoUrl: "https://example.test/new.png" });

        expect(getCachedPublicProfile("user-a")).toEqual({ name: "New Name", customPhotoUrl: "https://example.test/new.png" });
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
        expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/users/user-a/public-profile", { method: "GET" });
    });

    it("selects a non-empty custom photo before the provider photo", () => {
        expect(selectPublicProfilePhotoUrl({
            customPhotoUrl: "https://example.test/custom.png",
            photoUrl: "https://example.test/provider.png",
        })).toBe("https://example.test/custom.png");

        expect(selectPublicProfilePhotoUrl({
            customPhotoUrl: "  ",
            photoUrl: "https://example.test/provider.png",
        })).toBe("https://example.test/provider.png");

        expect(selectPublicProfilePhotoUrl({ customPhotoUrl: "", photoUrl: "" })).toBeUndefined();
    });

    it("clears cached profiles and pending lookups", () => {
        requestLastOrdersMock.mockResolvedValue({ name: "Alex" });

        void fetchPublicProfile("user-a");
        clearPublicProfileCache();

        expect(getCachedPublicProfile("user-a")).toBeUndefined();
    });

    it("does not restore an in-flight profile after the cache is cleared", async () => {
        let resolveProfile;
        requestLastOrdersMock.mockImplementation(() => new Promise((resolve) => {
            resolveProfile = resolve;
        }));

        const pending = fetchPublicProfile("user-a");
        clearPublicProfileCache();
        resolveProfile({ name: "Alex", photoUrl: "https://example.test/alex.png" });

        await pending;
        expect(getCachedPublicProfile("user-a")).toBeUndefined();
    });

    it("force-refreshes changed or removed profiles instead of reusing stale cache", async () => {
        requestLastOrdersMock
            .mockResolvedValueOnce({ name: "Old Name", photoUrl: "https://example.test/old.png" })
            .mockResolvedValueOnce({ name: "New Name", customPhotoUrl: "https://example.test/new.png" })
            .mockResolvedValueOnce({});

        expect(await fetchPublicProfile("user-a")).toEqual({ name: "Old Name", photoUrl: "https://example.test/old.png" });
        expect(await refreshPublicProfile("user-a")).toEqual({ name: "New Name", customPhotoUrl: "https://example.test/new.png" });
        expect(await refreshPublicProfile("user-a")).toEqual({});

        expect(getCachedPublicProfile("user-a")).toEqual({});
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(3);
    });
});
