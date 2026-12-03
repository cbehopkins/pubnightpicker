// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestLastOrdersMock, notifyErrorMock, getUserFacingErrorMessageMock, useRoleMock, useSelectorMock } = vi.hoisted(() => ({
    requestLastOrdersMock: vi.fn(),
    notifyErrorMock: vi.fn(),
    getUserFacingErrorMessageMock: vi.fn(() => "Unable to delete this message."),
    useRoleMock: vi.fn(),
    useSelectorMock: vi.fn(),
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("../../utils/notify", () => ({
    notifyError: notifyErrorMock,
}));

vi.mock("../../firebase", () => ({ db: {} }));

vi.mock("../../permissions", () => ({
    getUserFacingErrorMessage: getUserFacingErrorMessageMock,
}));

vi.mock("../../hooks/useRole", () => ({
    default: useRoleMock,
}));

vi.mock("react-redux", () => ({
    useSelector: useSelectorMock,
}));

import Message from "./Message";

beforeEach(() => {
    vi.clearAllMocks();
    useRoleMock.mockReturnValue(false);
    useSelectorMock.mockImplementation((selector) => selector({ auth: { uid: "owner-1" } }));
});

describe("Message avatar", () => {
    it("prefers a custom photo and falls back to the provider or unknown avatar", () => {
        const { rerender } = render(<Message
            message={{ id: "message-avatar", uid: "other-1", name: "Other", text: "Avatar" }}
            users={{ "other-1": { customPhotoUrl: "https://example.test/custom.png", photoUrl: "https://example.test/provider.png" } }}
        />);
        expect(screen.getByRole("img", { name: "user avatar" }).getAttribute("src")).toBe("https://example.test/custom.png");

        rerender(<Message
            message={{ id: "message-avatar", uid: "other-1", name: "Other", text: "Avatar" }}
            users={{ "other-1": { customPhotoUrl: "", photoUrl: "https://example.test/provider.png" } }}
        />);
        expect(screen.getByRole("img", { name: "user avatar" }).getAttribute("src")).toBe("https://example.test/provider.png");

        rerender(<Message
            message={{ id: "message-avatar", uid: "other-1", name: "Other", text: "Avatar" }}
            users={{ "other-1": { customPhotoUrl: "", photoUrl: "" } }}
        />);
        expect(screen.getByRole("img", { name: "user avatar" }).getAttribute("src")).toBe("/unknown_user.webp");
    });
});

describe("Message deletion", () => {
    it("deletes an own global message through the authenticated scoped API", async () => {
        requestLastOrdersMock.mockResolvedValue(undefined);

        render(<Message
            message={{ id: "message-1", uid: "owner-1", name: "Owner", text: "Hello" }}
            users={{}}
            scope={{ scopeType: "global", scopeId: "main" }}
        />);

        fireEvent.click(screen.getByRole("button", { name: "Delete Message" }));

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith(
                "/api/chat/global/main/messages/message-1",
                { method: "DELETE" }
            );
        });
    });

    it("uses the explicit Meet scope and allows a moderator to delete another user's message", async () => {
        useRoleMock.mockReturnValue(true);
        requestLastOrdersMock.mockResolvedValue(undefined);

        render(<Message
            message={{ id: "message-2", uid: "other-1", name: "Other", text: "Meet hello" }}
            users={{}}
            scope={{ scopeType: "event", scopeId: "meet-7" }}
        />);

        fireEvent.click(screen.getByRole("button", { name: "Delete Message" }));

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith(
                "/api/chat/meet/meet-7/messages/message-2",
                { method: "DELETE" }
            );
        });
    });

    it("supports the public Meet scope directly", async () => {
        requestLastOrdersMock.mockResolvedValue(undefined);

        render(<Message
            message={{ id: "message-meet", uid: "owner-1", name: "Owner", text: "Meet API scope" }}
            users={{}}
            scope={{ scopeType: "meet", scopeId: "meet-9" }}
        />);

        fireEvent.click(screen.getByRole("button", { name: "Delete Message" }));

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith(
                "/api/chat/meet/meet-9/messages/message-meet",
                { method: "DELETE" }
            );
        });
    });

    it("disables the affordance while deletion is pending", async () => {
        let resolveDelete;
        requestLastOrdersMock.mockImplementation(() => new Promise((resolve) => { resolveDelete = resolve; }));

        render(<Message
            message={{ id: "message-3", uid: "owner-1", name: "Owner", text: "Pending" }}
            users={{}}
            scope={{ scopeType: "global", scopeId: "main" }}
        />);

        fireEvent.click(screen.getByRole("button", { name: "Delete Message" }));

        expect(screen.getByRole("button", { name: "Delete Message" })).toBeDisabled();
        resolveDelete();
        await waitFor(() => expect(screen.getByRole("button", { name: "Delete Message" })).not.toBeDisabled());
    });

    it("reports a failed deletion and leaves the message available", async () => {
        requestLastOrdersMock.mockRejectedValue(new Error("Delete failed"));

        render(<Message
            message={{ id: "message-4", uid: "owner-1", name: "Owner", text: "Keep me" }}
            users={{}}
            scope={{ scopeType: "global", scopeId: "main" }}
        />);

        fireEvent.click(screen.getByRole("button", { name: "Delete Message" }));

        await waitFor(() => expect(notifyErrorMock).toHaveBeenCalledWith("Unable to delete this message."));
        expect(screen.getByText("Keep me")).toBeTruthy();
    });
});
