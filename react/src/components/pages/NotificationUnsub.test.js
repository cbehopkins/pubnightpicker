// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";

const { authState, notifyErrorMock, requestLastOrdersMock } = vi.hoisted(() => ({
    authState: { loggedIn: true, uid: "user-1" },
    notifyErrorMock: vi.fn(),
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("react-redux", () => ({
    useSelector: (selector) => selector({ auth: authState }),
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("../../utils/notify", () => ({
    notifyError: notifyErrorMock,
}));

import NotificationUnsub, { loader } from "./NotificationUnsub";

function renderUnsubscribe(path) {
    const router = createMemoryRouter([
        { path: "/", element: <p>Home</p> },
        {
            path: "/preferences/:userId",
            id: "user_id",
            loader,
            element: <NotificationUnsub />,
        },
    ], { initialEntries: [path] });

    render(<RouterProvider router={router} />);
    return router;
}

beforeEach(() => {
    authState.loggedIn = true;
    authState.uid = "user-1";
    notifyErrorMock.mockReset();
    requestLastOrdersMock.mockReset();
    requestLastOrdersMock.mockResolvedValue({});
});

afterEach(cleanup);

describe("NotificationUnsub", () => {
    it("updates the signed-in user's private email preference before navigating", async () => {
        const router = renderUnsubscribe("/preferences/user-1");

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith(
                "/api/users/user-1/private-profile",
                {
                    method: "PATCH",
                    body: { notificationEmailEnabled: false },
                },
            );
        });
        await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    });

    it("does not apply an unsubscribe link for another signed-in user", async () => {
        renderUnsubscribe("/preferences/other-user");

        expect(await screen.findByText(/not logged in as/i)).toBeTruthy();
        expect(requestLastOrdersMock).not.toHaveBeenCalled();
    });

    it("requires a signed-in user before applying the unsubscribe link", async () => {
        authState.loggedIn = false;
        authState.uid = null;

        renderUnsubscribe("/preferences/user-1");

        expect(await screen.findByText(/log in and retry/i)).toBeTruthy();
        expect(requestLastOrdersMock).not.toHaveBeenCalled();
    });

    it("keeps the user on the page and reports a missing private profile", async () => {
        requestLastOrdersMock.mockRejectedValueOnce(
            Object.assign(new Error("The private profile was not found."), { status: 404 }),
        );
        const router = renderUnsubscribe("/preferences/user-1");

        expect(await screen.findByRole("alert")).toHaveTextContent(/unable to unsubscribe/i);
        expect(notifyErrorMock).toHaveBeenCalledWith("The private profile was not found.");
        expect(router.state.location.pathname).toBe("/preferences/user-1");
    });

    it("reports backend failures without navigating away", async () => {
        requestLastOrdersMock.mockRejectedValueOnce(new Error("Last Orders is unavailable."));
        const router = renderUnsubscribe("/preferences/user-1");

        expect(await screen.findByRole("alert")).toHaveTextContent(/unable to unsubscribe/i);
        expect(notifyErrorMock).toHaveBeenCalledWith("Last Orders is unavailable.");
        expect(router.state.location.pathname).toBe("/preferences/user-1");
    });
});