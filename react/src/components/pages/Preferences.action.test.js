// @vitest-environment jsdom

import { beforeEach, describe, expect, it, vi } from "vitest";

const {
    getStateMock,
    notifyErrorMock,
    requestLastOrdersMock,
} = vi.hoisted(() => {
    return {
        getStateMock: vi.fn(),
        notifyErrorMock: vi.fn(),
        requestLastOrdersMock: vi.fn(async () => ({})),
    };
});

vi.mock("../../store", () => {
    return {
        store: {
            getState: getStateMock,
        },
    };
});

vi.mock("../../firebase", () => ({
    reauthenticatePasswordUser: vi.fn(async () => ({ ok: true })),
    requestLoginEmailChange: vi.fn(async () => ({ ok: true })),
}));

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("../../utils/notify", () => {
    return {
        notifyError: notifyErrorMock,
    };
});

import { action } from "./Preferences";
import { savePreferences } from "./PreferencesForm";

function createRequest(formValues) {
    return new Request("http://localhost/preferences", {
        method: "POST",
        body: new URLSearchParams(formValues),
    });
}

describe("Preferences action push preferences writes", () => {
    beforeEach(() => {
        getStateMock.mockReset();
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({});
        notifyErrorMock.mockReset();

        getStateMock.mockReturnValue({
            auth: {
                loggedIn: true,
                uid: "user-1",
                photoUrl: "https://example.com/avatar.png",
            },
        });
    });

    it("writes pushPreferences when push_prefs_visible is submitted", async () => {
        const response = await action({
            request: createRequest({
                name: "Alice",
                email: "alice@example.com",
                avatar: "https://example.com/avatar.png",
                default_arrival_time: "18:45",
                push_prefs_visible: "1",
                push_poll_opens: "on",
                push_poll_completes: "on",
                push_global_chat: "on",
            }),
            params: {},
        });

        const privateCall = requestLastOrdersMock.mock.calls.find(([path]) => path.endsWith("/private-profile"));
        expect(privateCall[1]).toEqual(expect.objectContaining({
            method: "PATCH",
            body: expect.objectContaining({
                defaultArrivalTime: "18:45",
                pushPreferences: {
                    pollOpens: true,
                    pollCompletes: true,
                    globalChat: true,
                    eventChat: false,
                },
            }),
        }));
        expect(response.status).toBe(302);
        expect(response.headers.get("Location")).toBe("/");
    });

    it("does not write pushPreferences when push_prefs_visible is absent", async () => {
        await action({
            request: createRequest({
                name: "Alice",
                email: "alice@example.com",
                avatar: "https://example.com/avatar.png",
            }),
            params: {},
        });

        const privateCall = requestLastOrdersMock.mock.calls.find(([path]) => path.endsWith("/private-profile"));
        expect(privateCall[1].body.defaultArrivalTime).toBe("19:30");
        expect(privateCall[1].body).not.toHaveProperty("pushPreferences");
    });

    it("normalizes invalid default_arrival_time to 19:30", async () => {
        await action({
            request: createRequest({
                name: "Alice",
                email: "alice@example.com",
                avatar: "https://example.com/avatar.png",
                default_arrival_time: "invalid",
            }),
            params: {},
        });

        const privateCall = requestLastOrdersMock.mock.calls.find(([path]) => path.endsWith("/private-profile"));
        expect(privateCall[1].body.defaultArrivalTime).toBe("19:30");
    });
});

describe("savePreferences API writes", () => {
    beforeEach(() => {
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({});
    });

    it("patches public and private profiles through API endpoints", async () => {
        const formData = new FormData();
        formData.set("name", "Bob");
        formData.set("email", "bob@example.com");
        formData.set("avatar", "https://example.com/custom.png");
        formData.set("default_arrival_time", "20:00");

        await savePreferences({
            uid: "other-user",
            formData,
            providerPhotoUrl: "https://example.com/provider.png",
            customPhotoUrl: "",
        });

        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/users/other-user/public-profile",
            expect.objectContaining({
                method: "PATCH",
                body: expect.objectContaining({
                    name: "Bob",
                    photoUrl: "https://example.com/provider.png",
                    customPhotoUrl: "https://example.com/custom.png",
                }),
            }),
        );
        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/users/other-user/private-profile",
            expect.objectContaining({
                method: "PATCH",
                body: expect.objectContaining({
                    notificationEmail: "bob@example.com",
                    defaultArrivalTime: "20:00",
                }),
            }),
        );
        const privateCall = requestLastOrdersMock.mock.calls.find(([path]) => path.endsWith("/private-profile"));
        expect(privateCall[1].body).not.toHaveProperty("pushPreferences");
    });
});

describe("savePreferences", () => {
    beforeEach(() => {
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({});
        notifyErrorMock.mockReset();
    });

    it("writes to the supplied uid rather than the signed-in user", async () => {
        const formData = new FormData();
        formData.set("name", "Bob");
        formData.set("email", "bob@example.com");
        formData.set("avatar", "");
        formData.set("default_arrival_time", "20:00");

        await savePreferences({
            uid: "other-user",
            formData,
            providerPhotoUrl: "https://example.com/bob.png",
            customPhotoUrl: "",
        });

        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/users/other-user/private-profile",
            expect.objectContaining({
                method: "PATCH",
                body: expect.objectContaining({ notificationEmail: "bob@example.com" }),
            }),
        );
        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            "/api/users/other-user/public-profile",
            expect.objectContaining({
                method: "PATCH",
                body: expect.objectContaining({
                    name: "Bob",
                    photoUrl: "https://example.com/bob.png",
                    customPhotoUrl: "",
                }),
            }),
        );
    });

    it("writes custom avatar metadata only to user-public", async () => {
        const formData = new FormData();
        formData.set("name", "Alice");
        formData.set("avatar", "https://example.com/custom.png");

        const saved = await savePreferences({
            uid: "user-1",
            formData,
            providerPhotoUrl: "https://example.com/provider.png",
            customPhotoUrl: "",
        });

        expect(saved).toBe(true);
        const publicCall = requestLastOrdersMock.mock.calls.find(([path]) => path.endsWith("/public-profile"));
        expect(publicCall[1].body).not.toHaveProperty("notificationEmail");
        expect(publicCall[1].body).toEqual(expect.objectContaining({
            photoUrl: "https://example.com/provider.png",
            customPhotoUrl: "https://example.com/custom.png",
        }));
    });
});
