// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ChatPage from "./ChatPage";

const {
    useSelectorMock,
    useAuthStateMock,
    useRoleMock,
    useNavigateMock,
    useParamsMock,
    chatBoxMock,
    requestLastOrdersMock,
    setEventChatMutedMock,
    setGlobalChatMutedMock,
} = vi.hoisted(() => ({
    useSelectorMock: vi.fn(),
    useAuthStateMock: vi.fn(),
    useRoleMock: vi.fn(),
    useNavigateMock: vi.fn(),
    useParamsMock: vi.fn(),
    chatBoxMock: vi.fn(() => <div data-testid="chat-box" />),
    requestLastOrdersMock: vi.fn(),
    setEventChatMutedMock: vi.fn(),
    setGlobalChatMutedMock: vi.fn(),
}));

vi.mock("react-redux", () => ({
    useSelector: useSelectorMock,
}));

vi.mock("react-firebase-hooks/auth", () => ({
    useAuthState: useAuthStateMock,
}));

vi.mock("../../hooks/useRole", () => ({
    default: useRoleMock,
}));

vi.mock("../chat/ChatBox", () => ({
    default: chatBoxMock,
}));

vi.mock("react-router-dom", async () => {
    const actual = await vi.importActual("react-router-dom");
    return {
        ...actual,
        Link: ({ children, to }) => <a href={to}>{children}</a>,
        useNavigate: useNavigateMock,
        useParams: useParamsMock,
    };
});

vi.mock("../../firebase", () => ({
    auth: {},
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("../../push/webPush", () => ({
    setEventChatMuted: setEventChatMutedMock,
    setGlobalChatMuted: setGlobalChatMutedMock,
}));

describe("ChatPage", () => {
    beforeEach(() => {
        useSelectorMock.mockReset();
        useRoleMock.mockReset();
        useNavigateMock.mockReset();
        useParamsMock.mockReset();
        chatBoxMock.mockClear();
        requestLastOrdersMock.mockReset();
        setEventChatMutedMock.mockReset();
        setGlobalChatMutedMock.mockReset();

        useSelectorMock.mockImplementation((selector) => selector({ auth: { loggedIn: true, uid: "user-1" } }));
        useAuthStateMock.mockReturnValue([{ uid: "user-1" }, false]);
        useRoleMock.mockReturnValue(true);
        useNavigateMock.mockReturnValue(vi.fn());
        useParamsMock.mockReturnValue({});
        requestLastOrdersMock.mockResolvedValue({ webPushEnabled: true, pushPreferences: {} });
        setEventChatMutedMock.mockResolvedValue(undefined);
        setGlobalChatMutedMock.mockResolvedValue(undefined);
    });

    it("renders global chat by default", () => {
        render(<ChatPage />);

        expect(screen.getByText("Chat Page")).toBeTruthy();
        expect(chatBoxMock).toHaveBeenCalledWith(
            { scope: undefined },
            expect.anything(),
        );
    });

    it("keeps ChatBox mounted so it can present a lost chat permission", () => {
        useRoleMock.mockReturnValue(false);

        render(<ChatPage />);

        expect(chatBoxMock).toHaveBeenCalledWith(
            { scope: undefined },
            expect.anything(),
        );
    });

    it("renders Meet Chat with the public meet scope", async () => {
        useParamsMock.mockReturnValue({ meetId: "poll-42" });

        render(<ChatPage />);

        expect(screen.getByText("Meet Chat")).toBeTruthy();
        expect(screen.getByRole("link", { name: "Back to current meets" }).getAttribute("href")).toBe("/current_meets");
        expect(chatBoxMock).toHaveBeenCalledWith(
            { scope: { scopeType: "meet", scopeId: "poll-42" } },
            expect.anything(),
        );
        await waitFor(() => {
            expect(within(document.body).getByText("Meet chat notifications are enabled for this Meet.")).toBeTruthy();
        });
    });

    it("does not redirect a Meet Chat deep link while Firebase Auth is loading", async () => {
        const navigate = vi.fn();
        useSelectorMock.mockImplementation((selector) => selector({ auth: { loggedIn: false, uid: null } }));
        useAuthStateMock.mockReturnValue([null, true]);
        useParamsMock.mockReturnValue({ meetId: "meet-42" });
        useNavigateMock.mockReturnValue(navigate);

        const rendered = render(<ChatPage />);
        expect(navigate).not.toHaveBeenCalled();

        useAuthStateMock.mockReturnValue([{ uid: "user-1" }, false]);
        rendered.rerender(<ChatPage />);

        await waitFor(() => expect(chatBoxMock).toHaveBeenCalled());
        expect(navigate).not.toHaveBeenCalled();
    });

    it("hides mute button when push notifications are not enabled", async () => {
        requestLastOrdersMock.mockResolvedValue({ webPushEnabled: false, pushPreferences: {} });
        useParamsMock.mockReturnValue({ meetId: "poll-42" });

        const rendered = render(<ChatPage />);

        await waitFor(() => {
            expect(requestLastOrdersMock).toHaveBeenCalledWith(
                "/api/users/user-1/private-profile",
                { method: "GET" },
            );
        });
        expect(within(rendered.container).queryByRole("button", { name: /mute/i })).toBeNull();
    });

    it("recognises an existing mute preference for the Meet", async () => {
        requestLastOrdersMock.mockResolvedValue({
            webPushEnabled: true,
            pushPreferences: { eventChatMutedPollIds: ["poll-42"] },
        });
        useParamsMock.mockReturnValue({ meetId: "poll-42" });

        render(<ChatPage />);

        expect(await screen.findByRole("button", { name: "Unmute Meet chat notifications" })).toBeTruthy();
        expect(screen.getByText("Meet chat notifications are muted for this Meet.")).toBeTruthy();
    });

    it("toggles Meet Chat mute for the current Meet", async () => {
        useParamsMock.mockReturnValue({ meetId: "poll-42" });

        const rendered = render(<ChatPage />);

        const button = await waitFor(() =>
            within(rendered.container).getByRole("button", {
                name: "Mute Meet chat notifications",
            })
        );
        fireEvent.click(button);

        await waitFor(() => {
            expect(setEventChatMutedMock).toHaveBeenCalledWith("user-1", "poll-42", true);
        });
        expect(rendered.getByText("Meet chat notifications are muted for this Meet.")).toBeTruthy();
    });

    it("toggles global chat mute on the main chat page", async () => {
        const rendered = render(<ChatPage />);

        await waitFor(() => {
            expect(within(rendered.container).getByText("Global chat notifications are enabled.")).toBeTruthy();
        });

        const button = within(rendered.container).getByRole("button", {
            name: "Mute global chat notifications",
        });
        fireEvent.click(button);

        await waitFor(() => {
            expect(setGlobalChatMutedMock).toHaveBeenCalledWith("user-1", true);
        });
        expect(within(rendered.container).getByText("Global chat notifications are muted.")).toBeTruthy();
    });
});
