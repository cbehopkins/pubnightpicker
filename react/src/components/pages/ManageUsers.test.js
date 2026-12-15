// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ManageUsers, { ManageUserDetail } from "./ManageUsers";

vi.mock("react-redux", () => {
    return {
        useSelector: (selector) => selector({
            auth: {
                uid: "admin-user",
                email: "admin@example.com",
            },
        }),
    };
});

const {
    useAllRolesMock,
    useIsMobileViewMock,
    preferencesFormMock,
    requestLastOrdersMock,
    notifyInfoMock,
    setRoleGrantMock,
} = vi.hoisted(() => {
    return {
        useAllRolesMock: vi.fn(),
        useIsMobileViewMock: vi.fn(),
        preferencesFormMock: vi.fn(),
        requestLastOrdersMock: vi.fn(),
        notifyInfoMock: vi.fn(),
        setRoleGrantMock: vi.fn(),
    };
});

vi.mock("./PreferencesForm", () => ({
    default: (props) => {
        preferencesFormMock(props);
        return (
            <div data-testid="preferences-form">
                Editing {props.uid}
                <button type="button" onClick={props.onCancel}>Close editor</button>
            </div>
        );
    },
}));

vi.mock("../UI/Modal", () => ({
    default: ({ children }) => <div role="dialog">{children}</div>,
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("../../utils/notify", () => ({
    notifyError: vi.fn(),
    notifyInfo: notifyInfoMock,
}));

vi.mock("../../hooks/useRoles", () => {
    return {
        useAllRoles: useAllRolesMock,
    };
});

vi.mock("../../hooks/useIsMobileView", () => {
    return {
        useIsMobileView: useIsMobileViewMock,
    };
});

vi.mock("../ProtectedRoute", () => {
    return {
        default: (Component) => Component,
    };
});

vi.mock("../../firebase", () => {
    return {
        db: {},
    };
});

vi.mock("firebase/firestore", () => {
    return {
        doc: vi.fn(() => ({})),
        deleteField: vi.fn(() => "DELETE_FIELD"),
        updateDoc: vi.fn(async () => undefined),
        setDoc: vi.fn(async () => undefined),
    };
});

function renderManageUserDetail(uid) {
    return render(
        <MemoryRouter initialEntries={[`/admin/users/${uid}`]}>
            <Routes>
                <Route path="/admin/users/:userId" element={<ManageUserDetail />} />
                <Route path="/admin/users" element={<div>Users list</div>} />
            </Routes>
        </MemoryRouter>
    );
}

async function confirmAdminDeletion(email) {
    fireEvent.click(await screen.findByRole("button", { name: "Delete User" }));
    fireEvent.click(await screen.findByRole("button", { name: "Continue" }));

    const confirmation = await screen.findByLabelText(`Type ${email} to confirm.`);
    fireEvent.change(confirmation, { target: { value: email } });
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete User" }));
}

describe("ManageUsers responsive layout", () => {
    beforeEach(() => {
        sessionStorage.clear();
        useAllRolesMock.mockReset();
        setRoleGrantMock.mockReset();
        useIsMobileViewMock.mockReset();
        preferencesFormMock.mockClear();
        requestLastOrdersMock.mockReset();

        requestLastOrdersMock.mockResolvedValue({
            users: [
                { uid: "uid-a", name: "Alpha User", email: "alpha@example.com" },
                { uid: "uid-b", name: "Bravo User", email: "bravo@example.com" },
            ],
        });

        setRoleGrantMock.mockResolvedValue(undefined);
        useAllRolesMock.mockReturnValue({
            roles: { admin: { "uid-a": true } },
            loading: false,
            errorMessage: null,
            retry: vi.fn(),
            setRoleGrant: setRoleGrantMock,
        });
    });

    it("shows an alphabetical name list on narrow screens", async () => {
        useIsMobileViewMock.mockReturnValue(true);

        render(
            <MemoryRouter>
                <ManageUsers />
            </MemoryRouter>
        );

        const links = await screen.findAllByRole("link");
        expect(links[0].textContent).toContain("Alpha User");
        expect(links[0].getAttribute("href")).toBe("/admin/users/uid-a");
        expect(links[1].textContent).toContain("Bravo User");
        expect(links[1].getAttribute("href")).toBe("/admin/users/uid-b");
        expect(useIsMobileViewMock).toHaveBeenCalledWith(1200);
    });

    it("keeps table layout on wide screens and links names to detail pages", async () => {
        useIsMobileViewMock.mockReturnValue(false);

        render(
            <MemoryRouter>
                <ManageUsers />
            </MemoryRouter>
        );

        const table = await screen.findByRole("table");
        const headers = within(table).getAllByRole("columnheader");
        expect(within(table).getByRole("columnheader", { name: "Name" })).toBeInTheDocument();
        for (const header of headers) {
            expect(header).toHaveClass("sticky-top", "bg-body");
        }
        const alphaLink = screen.getByRole("link", { name: "Alpha User" });
        expect(alphaLink.getAttribute("href")).toBe("/admin/users/uid-a");
    });

    it("shows explicit grants separately from permissions inherited by an administrator", async () => {
        useIsMobileViewMock.mockReturnValue(false);

        render(
            <MemoryRouter>
                <ManageUsers />
            </MemoryRouter>
        );

        const row = (await screen.findByRole("link", { name: "Alpha User" })).closest("tr");
        expect(row.querySelector('input[name="admin"]').checked).toBe(true);
        expect(row.querySelector('input[name="canChat"]').checked).toBe(false);
        expect(screen.getByText(/explicit global grants/i)).toBeTruthy();

        fireEvent.click(row.querySelector('input[name="canChat"]'));
        await waitFor(() => {
            expect(setRoleGrantMock).toHaveBeenCalledWith("canChat", "uid-a", true);
        });
    });

    it("loads user records only through the admin list API", async () => {
        useIsMobileViewMock.mockReturnValue(false);

        render(
            <MemoryRouter>
                <ManageUsers />
            </MemoryRouter>
        );

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith("/api/admin/users", { method: "GET" });
        });
        expect(await screen.findByRole("link", { name: "Alpha User" })).toBeTruthy();
        expect(screen.queryByText("Private Alpha")).toBeNull();
    });

    it("opens preferences for the selected user and closes the editor", async () => {
        useIsMobileViewMock.mockReturnValue(false);

        render(
            <MemoryRouter>
                <ManageUsers />
            </MemoryRouter>
        );

        const alphaLink = await screen.findByRole("link", { name: "Alpha User" });
        const alphaRow = alphaLink.closest("tr");
        fireEvent.click(alphaRow.querySelector("button.btn-primary"));

        expect(screen.getByTestId("preferences-form").textContent).toContain("Editing uid-a");
        expect(preferencesFormMock).toHaveBeenLastCalledWith(expect.objectContaining({
            uid: "uid-a",
            isAdminEditing: true,
            method: "post",
        }));

        fireEvent.click(screen.getByRole("button", { name: "Close editor" }));

        expect(screen.queryByTestId("preferences-form")).toBeNull();
    });

    it("renders the dedicated manage-user detail page with the same permission controls", async () => {
        useIsMobileViewMock.mockReturnValue(false);

        render(
            <MemoryRouter initialEntries={["/admin/users/uid-a"]}>
                <Routes>
                    <Route path="/admin/users/:userId" element={<ManageUserDetail />} />
                </Routes>
            </MemoryRouter>
        );

        expect(await screen.findByRole("heading", { name: "Manage User" })).toBeTruthy();
        expect(screen.getByRole("link", { name: "Back to Manage Users" }).getAttribute("href")).toBe("/admin/users");
        expect(screen.getByRole("checkbox", { name: "Admin" })).toBeTruthy();
        expect(screen.getByRole("checkbox", { name: "Can Chat" })).toBeTruthy();
    });

    it("submits confirmed user deletion through the Last Orders API", async () => {
        useIsMobileViewMock.mockReturnValue(false);
        requestLastOrdersMock.mockResolvedValueOnce({
            users: [{ uid: "uid-a", name: "Alpha User", email: "alpha@example.com" }],
        }).mockResolvedValueOnce({ request_id: "request-1", status: "pending" })
            .mockResolvedValueOnce({ request_id: "request-1", status: "auth_delete_failed" });

        renderManageUserDetail("uid-a");
        await confirmAdminDeletion("alpha@example.com");

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenLastCalledWith("/api/deletion-requests", {
                method: "POST",
                body: { target_uid: "uid-a" },
            });
        });
        expect(await screen.findByText("Deletion failed with status auth_delete_failed. Deletion was not confirmed.")).toBeTruthy();
        expect(sessionStorage.getItem("pubnightpicker.adminDeletionRequestId:admin-user:uid-a")).toBe("request-1");
        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/deletion-requests/request-1",
            expect.objectContaining({ method: "GET" })
        );
        expect(notifyInfoMock).toHaveBeenCalledWith("Deletion request accepted (pending). Request ID: request-1");
    });

    it("shows pending deletion status as queued or executing", async () => {
        useIsMobileViewMock.mockReturnValue(false);
        requestLastOrdersMock.mockResolvedValueOnce({
            users: [{ uid: "uid-a", name: "Alpha User", email: "alpha@example.com" }],
        }).mockResolvedValueOnce({ request_id: "request-1", status: "pending" })
            .mockResolvedValueOnce({ request_id: "request-1", status: "pending" });

        renderManageUserDetail("uid-a");
        await confirmAdminDeletion("alpha@example.com");

        expect(await screen.findByText("Deletion is pending (queued or being processed). Deletion is not confirmed complete.")).toBeTruthy();
    });

    it("reports completed deletion only after the status API confirms Auth deletion", async () => {
        useIsMobileViewMock.mockReturnValue(false);
        requestLastOrdersMock.mockResolvedValueOnce({
            users: [{ uid: "uid-a", name: "Alpha User", email: "alpha@example.com" }],
        }).mockResolvedValueOnce({ request_id: "request-1", status: "pending" })
            .mockResolvedValueOnce({ request_id: "request-1", status: "auth_deleted" });

        renderManageUserDetail("uid-a");
        await confirmAdminDeletion("alpha@example.com");

        expect(await screen.findByText("Deletion completed.")).toBeTruthy();
        expect(screen.getByRole("button", { name: "Deletion confirmed" }).disabled).toBe(true);
    });

    it("restores terminal status when the deleted user is no longer listed", async () => {
        sessionStorage.setItem("pubnightpicker.adminDeletionRequestId:admin-user:uid-a", "request-1");
        useIsMobileViewMock.mockReturnValue(false);
        requestLastOrdersMock.mockResolvedValueOnce({
            users: [{ uid: "other-user", name: "Other User", email: "other@example.com" }],
        }).mockResolvedValueOnce({ request_id: "request-1", status: "auth_delete_failed" });

        renderManageUserDetail("uid-a");

        expect(await screen.findByText("User not found.")).toBeTruthy();
        expect(await screen.findByText("Deletion failed with status auth_delete_failed. Deletion was not confirmed.")).toBeTruthy();
        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/deletion-requests/request-1",
            expect.objectContaining({ method: "GET" })
        );
    });

    it("prohibits deleting the signed-in administrator through Manage Users", async () => {
        useIsMobileViewMock.mockReturnValue(false);
        requestLastOrdersMock.mockResolvedValueOnce({
            users: [{ uid: "admin-user", name: "Current Admin", email: "admin@example.com" }],
        });

        render(
            <MemoryRouter initialEntries={["/admin/users/admin-user"]}>
                <Routes>
                    <Route path="/admin/users/:userId" element={<ManageUserDetail />} />
                </Routes>
            </MemoryRouter>
        );

        const deleteButton = await screen.findByRole("button", { name: "Delete User" });
        expect(deleteButton.disabled).toBe(true);
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
    });
});
