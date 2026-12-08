// @vitest-environment jsdom

import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const {
    docMock,
    getDocMock,
    requestLastOrdersMock,
    serverTimestampMock,
    setDocMock,
    updateDocMock,
} = vi.hoisted(() => ({
    docMock: vi.fn((...segments) => segments.join("/")),
    getDocMock: vi.fn(),
    requestLastOrdersMock: vi.fn(),
    serverTimestampMock: vi.fn(() => "server-timestamp"),
    setDocMock: vi.fn(),
    updateDocMock: vi.fn(),
}));

vi.mock("../firebase", () => ({ db: "db" }));
vi.mock("firebase/firestore", () => ({
    arrayRemove: vi.fn(),
    arrayUnion: vi.fn(),
    doc: docMock,
    getDoc: getDocMock,
    serverTimestamp: serverTimestampMock,
    setDoc: setDocMock,
    updateDoc: updateDocMock,
}));
vi.mock("../utils/lastOrdersApi", () => ({ requestLastOrders: requestLastOrdersMock }));

let touchCurrentWebPushEndpoint;
let enableWebPush;
let preparePushSignOut;
let releasePushSignOut;
let setEventChatMuted;
let setGlobalChatMuted;
let setWebPushPreference;

describe("web push VAPID rotation", () => {
    beforeAll(async () => {
        vi.stubEnv("VITE_ENABLE_WEB_PUSH", "true");
        vi.stubEnv("VITE_WEB_PUSH_PUBLIC_KEY", "BAUG");
        ({
            touchCurrentWebPushEndpoint,
            enableWebPush,
            preparePushSignOut,
            releasePushSignOut,
            setEventChatMuted,
            setGlobalChatMuted,
            setWebPushPreference,
        } = await import("./webPush"));
    });

    beforeEach(() => {
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({ endpoint_id: "ep_1234abcd" });
        releasePushSignOut("user-1");
        releasePushSignOut("user-prompt-pending");
        docMock.mockClear();
        getDocMock.mockReset();
        getDocMock.mockResolvedValue({ exists: () => false });
        serverTimestampMock.mockClear();
        setDocMock.mockReset();
        updateDocMock.mockReset();

        Object.defineProperty(window, "PushManager", {
            configurable: true,
            value: function PushManager() { },
        });
        Object.defineProperty(window, "Notification", {
            configurable: true,
            value: { permission: "granted", requestPermission: vi.fn().mockResolvedValue("granted") },
        });
    });

    it("replaces a subscription bound to the previous VAPID key", async () => {
        const unsubscribe = vi.fn().mockResolvedValue(true);
        const oldSubscription = {
            endpoint: "https://push.example.test/old",
            options: { applicationServerKey: new Uint8Array([1, 2, 3]).buffer },
            unsubscribe,
            toJSON: () => ({ keys: { p256dh: "old-p256dh", auth: "old-auth" } }),
        };
        const newSubscription = {
            endpoint: "https://push.example.test/new",
            options: { applicationServerKey: new Uint8Array([4, 5, 6]).buffer },
            toJSON: () => ({ keys: { p256dh: "new-p256dh", auth: "new-auth" } }),
        };
        const subscribe = vi.fn().mockResolvedValue(newSubscription);
        const registration = {
            pushManager: {
                getSubscription: vi.fn().mockResolvedValue(oldSubscription),
                subscribe,
            },
        };
        Object.defineProperty(navigator, "serviceWorker", {
            configurable: true,
            value: { register: vi.fn().mockResolvedValue(registration) },
        });
        await expect(touchCurrentWebPushEndpoint("user-1")).resolves.toBe(true);

        expect(unsubscribe).toHaveBeenCalledTimes(1);
        expect(subscribe).toHaveBeenCalledWith({
            userVisibleOnly: true,
            applicationServerKey: new Uint8Array([4, 5, 6]),
        });
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(
            1,
            "/api/users/user-1/push-endpoints/ep_1efe361a",
            expect.objectContaining({ method: "DELETE" }),
        );
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(
            2,
            "/api/users/user-1/push-endpoints",
            expect.objectContaining({
                method: "PUT",
                body: expect.objectContaining({
                    endpoint: newSubscription.endpoint,
                    p256dh: "new-p256dh",
                    auth: "new-auth",
                }),
            }),
        );
    });

    it("changes notification preferences through Last Orders", async () => {
        await setWebPushPreference("user-1", true);
        await setGlobalChatMuted("user-1", true);
        await setEventChatMuted("user-1", "meet-1", true);
        await setEventChatMuted("user-1", "meet-1", false);

        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(1, "/api/users/user-1/private-profile", {
            method: "PATCH",
            body: { webPushEnabled: true },
        });
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(2, "/api/users/user-1/private-profile", {
            method: "PATCH",
            body: { pushPreferences: { globalChat: false } },
        });
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(3, "/api/users/user-1/push-preferences/muted-meets/meet-1", {
            method: "PUT",
        });
        expect(requestLastOrdersMock).toHaveBeenNthCalledWith(4, "/api/users/user-1/push-preferences/muted-meets/meet-1", {
            method: "DELETE",
        });
    });

    it("cancels pending registration before sign-out without disabling other devices", async () => {
        let resolvePermission;
        globalThis.Notification.requestPermission = vi.fn(() => new Promise((resolve) => {
            resolvePermission = resolve;
        }));
        const unsubscribe = vi.fn().mockResolvedValue(true);
        const subscription = {
            endpoint: "https://push.example.test/current",
            options: { applicationServerKey: new Uint8Array([4, 5, 6]).buffer },
            unsubscribe,
            toJSON: () => ({ keys: { p256dh: "p256dh", auth: "auth" } }),
        };
        const registration = { pushManager: { getSubscription: vi.fn().mockResolvedValue(subscription) } };
        Object.defineProperty(navigator, "serviceWorker", {
            configurable: true,
            value: { register: vi.fn().mockResolvedValue(registration) },
        });

        const enabling = enableWebPush("user-1");
        await Promise.resolve();
        const signingOut = preparePushSignOut("user-1");
        resolvePermission("granted");

        await expect(enabling).rejects.toThrow();
        await signingOut;

        expect(unsubscribe).toHaveBeenCalledTimes(1);
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
        expect(requestLastOrdersMock).toHaveBeenCalledWith(
            expect.stringMatching(/^\/api\/users\/user-1\/push-endpoints\/ep_[a-f0-9]+$/),
            expect.objectContaining({ method: "DELETE" }),
        );
        expect(requestLastOrdersMock.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(false);
        releasePushSignOut("user-1");
    });

    it("does not wait indefinitely for an unresolved browser permission prompt", async () => {
        let resolvePermission;
        globalThis.Notification.requestPermission = vi.fn(() => new Promise((resolve) => {
            resolvePermission = resolve;
        }));
        Object.defineProperty(navigator, "serviceWorker", {
            configurable: true,
            value: {
                register: vi.fn().mockResolvedValue({
                    pushManager: { getSubscription: vi.fn().mockResolvedValue(null) },
                }),
            },
        });

        const enabling = enableWebPush("user-prompt-pending");
        await Promise.resolve();
        const cleanup = preparePushSignOut("user-prompt-pending");
        const cleanupResult = await Promise.race([
            cleanup.then(() => "cleaned"),
            new Promise((resolve) => setTimeout(() => resolve("timed-out"), 50)),
        ]);
        resolvePermission("granted");
        await expect(enabling).rejects.toThrow("sign-out started");
        await cleanup;
        releasePushSignOut("user-prompt-pending");

        expect(cleanupResult).toBe("cleaned");
    });

    it("bounds sign-out cleanup when service-worker subscription lookup stalls", async () => {
        vi.useFakeTimers();
        Object.defineProperty(navigator, "serviceWorker", {
            configurable: true,
            value: { register: vi.fn(() => new Promise(() => {})) },
        });

        const cleanup = preparePushSignOut("user-stalled");
        const rejection = expect(cleanup).rejects.toThrow("Timed out while cleaning up this browser's push subscription");
        await vi.advanceTimersByTimeAsync(10_000);
        await rejection;
        releasePushSignOut("user-stalled");
        vi.useRealTimers();
    });

    it("waits for endpoint registration before deactivating the current subscription", async () => {
        let resolveRegistration;
        requestLastOrdersMock.mockImplementation((_path, options) => {
            if (options.method === "PUT") {
                return new Promise((resolve) => {
                    resolveRegistration = resolve;
                });
            }
            return Promise.resolve();
        });
        const unsubscribe = vi.fn().mockImplementation(async () => {
            currentSubscription = null;
            return true;
        });
        const subscription = {
            endpoint: "https://push.example.test/racing",
            options: { applicationServerKey: new Uint8Array([4, 5, 6]).buffer },
            unsubscribe,
            toJSON: () => ({ keys: { p256dh: "p256dh", auth: "auth" } }),
        };
        let currentSubscription = null;
        const registration = {
            pushManager: {
                getSubscription: vi.fn(async () => currentSubscription),
                subscribe: vi.fn(async () => {
                    currentSubscription = subscription;
                    return subscription;
                }),
            },
        };
        Object.defineProperty(navigator, "serviceWorker", {
            configurable: true,
            value: { register: vi.fn().mockResolvedValue(registration) },
        });

        const enabling = enableWebPush("user-1");
        await vi.waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledTimes(1));
        const signingOut = preparePushSignOut("user-1");
        expect(unsubscribe).not.toHaveBeenCalled();
        expect(requestLastOrdersMock.mock.calls[0][1].signal).toBeUndefined();
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);
        resolveRegistration({ endpoint_id: "ep_1234abcd" });

        await expect(enabling).rejects.toThrow("sign-out started");
        await signingOut;
        releasePushSignOut("user-1");

        expect(requestLastOrdersMock.mock.calls.map(([, options]) => options.method)).toEqual(["PUT", "DELETE"]);
        expect(unsubscribe).toHaveBeenCalledTimes(1);
    });
});
