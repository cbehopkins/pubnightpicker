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
} from "./publicProfiles";

describe("publicProfiles", () => {
    beforeEach(() => {
        clearPublicProfileCache();
        requestLastOrdersMock.mockReset();
    });

    it("fetches a UID once and caches the public profile in memory", async () => {
        requestLastOrdersMock.mockResolvedValue({ name: "Alex", customPhotoUrl: "https://example.test/alex.png" });

        const first = await fetchPublicProfile("user-a");
        const second = await fetchPublicProfile("user-a");

        expect(first).toEqual({ name: "Alex", customPhotoUrl: "https://example.test/alex.png" });
        expect(second).toBe(first);
        expect(getCachedPublicProfile("user-a")).toBe(first);
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
        expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/users/user-a/public-profile", { method: "GET" });
    });

    it("clears cached profiles and pending lookups", () => {
        requestLastOrdersMock.mockResolvedValue({ name: "Alex" });

        void fetchPublicProfile("user-a");
        clearPublicProfileCache();

        expect(getCachedPublicProfile("user-a")).toBeUndefined();
    });
});
