// @vitest-environment jsdom

import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import useRole, { useRoleStatus } from "./useRole";

const { authState } = vi.hoisted(() => ({ authState: { uid: "admin-1", roles: {}, rolesStatus: "loading" } }));

vi.mock("react-redux", () => ({
    useSelector: (selector) => selector({ auth: authState }),
}));

describe("role selectors", () => {
    beforeEach(() => {
        authState.uid = "admin-1";
        authState.roles = {};
        authState.rolesStatus = "loading";
    });

    it("does not return stale grants while permissions are unavailable", () => {
        authState.roles = { admin: true };
        authState.rolesStatus = "stale";

        const role = renderHook(() => useRole("futureGroupScopedPermission"));
        const status = renderHook(() => useRoleStatus("futureGroupScopedPermission"));

        expect(role.result.current).toBe(false);
        expect(status.result.current).toEqual({ hasPermission: false, loading: true });
    });

    it("allows global administrators to inherit Group-scoped permissions when ready", () => {
        authState.roles = { admin: true };
        authState.rolesStatus = "ready";

        const role = renderHook(() => useRole("futureGroupScopedPermission"));
        const status = renderHook(() => useRoleStatus("futureGroupScopedPermission"));

        expect(role.result.current).toBe(true);
        expect(status.result.current).toEqual({ hasPermission: true, loading: false });
    });
});
