import { beforeEach, expect, it, vi } from "vitest";

const { requestMock, streamMock } = vi.hoisted(() => ({
    requestMock: vi.fn(),
    streamMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
    requestLastOrders: requestMock,
    streamLastOrders: streamMock,
}));

import {
    DEFAULT_NOTIFICATION_SETTINGS,
    setAdminDeletePaused,
    setNotificationSetting,
    watchAdminDeletePaused,
    watchNotificationSettings,
} from "./diagnosticsConfig";

beforeEach(() => {
    vi.clearAllMocks();
    streamMock.mockResolvedValue(undefined);
    requestMock.mockResolvedValue(undefined);
});

it("updates only the selected notification preference through Last Orders", async () => {
    await setNotificationSetting("NotifyPollActorWhenSilenced", true);
    expect(requestMock).toHaveBeenCalledWith("api/admin/diagnostics-config", {
        method: "PATCH",
        body: { notify_poll_actor_when_silenced: true },
    });
    expect(() => setNotificationSetting("unexpected", true)).toThrow(TypeError);
    expect(() => setNotificationSetting("SilenceNotifications", "true")).toThrow(TypeError);
});

it("maps live notification configuration and reports malformed stream data", () => {
    let options;
    streamMock.mockImplementation((_path, streamOptions) => {
        options = streamOptions;
        return Promise.resolve();
    });
    const onValue = vi.fn();
    const onError = vi.fn();
    const stop = watchNotificationSettings(onValue, onError);

    expect(streamMock).toHaveBeenCalledWith("api/admin/diagnostics-config/stream", expect.any(Object));
    options.onmessage({
        event: "diagnostics-config",
        data: JSON.stringify({
            silence_notifications: true,
            notify_poll_actor_when_silenced: true,
            keep_chat_notifications_when_silenced: false,
            admin_delete_paused: false,
        }),
    });
    expect(onValue).toHaveBeenCalledWith({
        ...DEFAULT_NOTIFICATION_SETTINGS,
        SilenceNotifications: true,
        NotifyPollActorWhenSilenced: true,
    });

    options.onmessage({ event: "diagnostics-config", data: "{}" });
    expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining("boolean") }));
    stop();
    expect(options.signal.aborted).toBe(true);
});

it("keeps the watcher active after a transient stream failure and accepts the recovered snapshot", () => {
    let options;
    streamMock.mockImplementation((_path, streamOptions) => {
        options = streamOptions;
        return Promise.resolve();
    });
    const onValue = vi.fn();
    const onError = vi.fn();
    const stop = watchNotificationSettings(onValue, onError);

    options.onerror(new Error("connection interrupted"));
    options.onmessage({
        event: "diagnostics-config",
        data: JSON.stringify({
            silence_notifications: false,
            notify_poll_actor_when_silenced: false,
            keep_chat_notifications_when_silenced: true,
            admin_delete_paused: false,
        }),
    });

    expect(onError).toHaveBeenCalledWith(expect.objectContaining({ message: "connection interrupted" }));
    expect(onValue).toHaveBeenCalledWith({
        ...DEFAULT_NOTIFICATION_SETTINGS,
        KeepChatNotificationsWhenSilenced: true,
    });
    stop();
});

it("shares one stream between consumers and stops it after the last consumer", () => {
    let options;
    streamMock.mockImplementation((_path, streamOptions) => {
        options = streamOptions;
        return new Promise(() => {});
    });
    const onNotifications = vi.fn();
    const onDelete = vi.fn();

    const stopNotifications = watchNotificationSettings(onNotifications, vi.fn());
    const stopDelete = watchAdminDeletePaused(onDelete, vi.fn());

    expect(streamMock).toHaveBeenCalledTimes(1);
    options.onmessage({
        event: "diagnostics-config",
        data: JSON.stringify({
            silence_notifications: true,
            notify_poll_actor_when_silenced: false,
            keep_chat_notifications_when_silenced: true,
            admin_delete_paused: true,
        }),
    });
    expect(onNotifications).toHaveBeenCalledWith({
        ...DEFAULT_NOTIFICATION_SETTINGS,
        SilenceNotifications: true,
        KeepChatNotificationsWhenSilenced: true,
    });
    expect(onDelete).toHaveBeenCalledWith(true);

    stopNotifications();
    expect(options.signal.aborted).toBe(false);
    stopDelete();
    expect(options.signal.aborted).toBe(true);
});

it("delivers pause updates and writes both pause directions through the API", async () => {
    let options;
    streamMock.mockImplementation((_path, streamOptions) => {
        options = streamOptions;
        return Promise.resolve();
    });
    const onValue = vi.fn();
    const onError = vi.fn();
    const stop = watchAdminDeletePaused(onValue, onError);
    options.onmessage({
        event: "diagnostics-config",
        data: JSON.stringify({
            silence_notifications: false,
            notify_poll_actor_when_silenced: false,
            keep_chat_notifications_when_silenced: false,
            admin_delete_paused: true,
        }),
    });
    expect(onValue).toHaveBeenCalledWith(true);

    await setAdminDeletePaused(false);
    expect(requestMock).toHaveBeenCalledWith("api/admin/diagnostics-config", {
        method: "PATCH",
        body: { admin_delete_paused: false },
    });
    expect(() => setAdminDeletePaused("false")).toThrow(TypeError);
    stop();
});
