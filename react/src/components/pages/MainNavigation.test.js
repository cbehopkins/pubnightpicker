// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";

const {
    fetchPublicProfileMock,
    preparePushSignOutMock,
    releasePushSignOutMock,
    logoutMock,
    signOutCurrentUserMock,
    state,
} = vi.hoisted(() => ({
    fetchPublicProfileMock: vi.fn(),
    preparePushSignOutMock: vi.fn(),
    releasePushSignOutMock: vi.fn(),
    logoutMock: vi.fn(),
    signOutCurrentUserMock: vi.fn(),
    state: {
        auth: { name: "User", uid: "user-1", loggedIn: true, email: "user@example.test" },
        admin: false,
    },
}));

vi.mock("react-redux", () => ({ useSelector: (selector) => selector(state) }));
vi.mock("../../firebase", () => ({ logout: logoutMock, signOutCurrentUser: signOutCurrentUserMock }));
vi.mock("../../push/webPush", () => ({
    preparePushSignOut: preparePushSignOutMock,
    releasePushSignOut: releasePushSignOutMock,
}));
vi.mock("../../hooks/useAdmin", () => ({ default: () => state.admin }));
vi.mock("../../hooks/useRole", () => ({ default: () => false }));
vi.mock("../../utils/publicProfiles", () => ({ fetchPublicProfile: fetchPublicProfileMock }));
vi.mock("../../utils/themeMode", () => ({
    applyThemeMode: vi.fn(),
    getStoredThemeMode: () => "light",
    subscribeToSystemThemeChanges: vi.fn(),
}));

let MainNavigation;

beforeAll(async () => {
    const overlayRoot = document.createElement("div");
    overlayRoot.id = "overlay-root";
    document.body.append(overlayRoot);
    ({ default: MainNavigation } = await import("./MainNavigation"));
});

beforeEach(() => {
    state.admin = false;
    preparePushSignOutMock.mockReset();
    releasePushSignOutMock.mockReset();
    signOutCurrentUserMock.mockReset();
    fetchPublicProfileMock.mockReset().mockResolvedValue({ name: "User" });
    signOutCurrentUserMock.mockResolvedValue({ ok: true });
});

describe("MainNavigation", () => {
    it("routes administrators to the collapsed Admin entry point", () => {
        state.admin = true;
        render(<MemoryRouter><MainNavigation /></MemoryRouter>);

        expect(screen.getByRole("link", { name: "Admin", exact: true })).toHaveAttribute("href", "/admin");
    });

    it("offers cleanup retry when browser endpoint deactivation fails", async () => {
        preparePushSignOutMock
            .mockRejectedValueOnce(new Error("Last Orders is unavailable"))
            .mockResolvedValueOnce({ endpointId: "ep_1" });

        render(<MemoryRouter><MainNavigation /></MemoryRouter>);
        fireEvent.click(screen.getByRole("button", { name: "Logout" }));

        expect(await screen.findByText(/notifications may continue on this browser/i)).toBeTruthy();
        expect(signOutCurrentUserMock).not.toHaveBeenCalled();

        fireEvent.click(screen.getByRole("button", { name: "Retry cleanup" }));
        await waitFor(() => expect(signOutCurrentUserMock).toHaveBeenCalledTimes(1));
        expect(preparePushSignOutMock).toHaveBeenCalledTimes(2);
    });

    it("allows sign-out anyway after warning that this browser may keep receiving notifications", async () => {
        preparePushSignOutMock.mockRejectedValue(new Error("Last Orders is unavailable"));

        render(<MemoryRouter><MainNavigation /></MemoryRouter>);
        fireEvent.click(screen.getByRole("button", { name: "Logout" }));

        expect(await screen.findByText(/notifications may continue on this browser/i)).toBeTruthy();
        fireEvent.click(screen.getByRole("button", { name: "Sign out anyway" }));

        await waitFor(() => expect(signOutCurrentUserMock).toHaveBeenCalledTimes(1));
        expect(preparePushSignOutMock).toHaveBeenCalledTimes(1);
    });
});
