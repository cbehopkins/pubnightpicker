// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetGroupMembership, hasFreshGroupMembership, rememberGroupMembership } from "./defaultGroupMembershipCache";

const day = 24 * 60 * 60 * 1000;
const values = new Map();
const storage = {
    getItem: vi.fn((key) => values.get(key) ?? null),
    setItem: vi.fn((key, value) => values.set(key, value)),
    removeItem: vi.fn((key) => values.delete(key)),
};

describe("default Group membership cache", () => {
    beforeEach(() => {
        values.clear();
        vi.clearAllMocks();
        vi.stubGlobal("localStorage", storage);
    });

    afterEach(() => vi.unstubAllGlobals());

    it("stores successful membership for 30 days, scoped by user and Group", () => {
        const now = 1_800_000_000_000;
        expect(rememberGroupMembership("user-a", "group-a", now)).toBe(true);
        expect(JSON.parse(storage.getItem("pubnightpicker:group-membership:v1:user-a:group-a"))).toEqual({
            version: 1,
            succeededAt: now,
        });
        expect(hasFreshGroupMembership("user-a", "group-a", now + 30 * day - 1)).toBe(true);
        expect(hasFreshGroupMembership("user-a", "group-a", now + 30 * day)).toBe(false);
        expect(hasFreshGroupMembership("user-b", "group-a", now + day)).toBe(false);
        expect(hasFreshGroupMembership("user-a", "group-b", now + day)).toBe(false);
    });

    it("treats malformed entries and unavailable storage as cache misses", () => {
        const key = "pubnightpicker:group-membership:v1:user-a:group-a";
        storage.setItem(key, "not-json");
        expect(hasFreshGroupMembership("user-a", "group-a")).toBe(false);
        expect(storage.getItem(key)).toBeNull();

        vi.stubGlobal("localStorage", undefined);
        expect(hasFreshGroupMembership("user-a", "group-a")).toBe(false);
        expect(rememberGroupMembership("user-a", "group-a")).toBe(false);
        expect(() => forgetGroupMembership("user-a", "group-a")).not.toThrow();
    });
});
