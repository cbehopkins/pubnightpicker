import { requestLastOrders, streamLastOrders } from "../utils/lastOrdersApi";

export const DIAGNOSTICS_CONFIG_COLLECTION = "config";
export const DIAGNOSTICS_CONFIG_DOCUMENT = "diagnostics";
const CONFIG_PATH = "api/admin/diagnostics-config";
const CONFIG_STREAM_PATH = `${CONFIG_PATH}/stream`;
const CONFIG_EVENT = "diagnostics-config";
export const DEFAULT_NOTIFICATION_SETTINGS = {
    SilenceNotifications: false,
    NotifyPollActorWhenSilenced: false,
    KeepChatNotificationsWhenSilenced: false,
};

const API_SETTING_FIELDS = {
    SilenceNotifications: "silence_notifications",
    NotifyPollActorWhenSilenced: "notify_poll_actor_when_silenced",
    KeepChatNotificationsWhenSilenced: "keep_chat_notifications_when_silenced",
};

function decodeConfiguration(message) {
    let data;
    try {
        data = JSON.parse(message.data);
    } catch {
        throw new Error("Last Orders returned invalid diagnostics configuration.");
    }
    if (!data || typeof data !== "object" || Array.isArray(data)) {
        throw new Error("Last Orders returned invalid diagnostics configuration.");
    }

    const settings = { ...DEFAULT_NOTIFICATION_SETTINGS };
    for (const [field, apiField] of Object.entries(API_SETTING_FIELDS)) {
        if (typeof data[apiField] !== "boolean") {
            throw new Error(`${apiField} must be a boolean.`);
        }
        settings[field] = data[apiField];
    }
    if (typeof data.admin_delete_paused !== "boolean") {
        throw new Error("admin_delete_paused must be a boolean.");
    }
    return { settings, adminDeletePaused: data.admin_delete_paused };
}

const configurationSubscribers = new Set();
let configurationController = null;

function startConfigurationStream() {
    if (configurationController) return;
    const controller = new AbortController();
    configurationController = controller;
    const reportError = (error) => {
        if (configurationController !== controller || controller.signal.aborted) return;
        for (const subscriber of configurationSubscribers) {
            subscriber.onError(error);
        }
    };
    try {
        void streamLastOrders(CONFIG_STREAM_PATH, {
            signal: controller.signal,
            onmessage(message) {
                if (configurationController !== controller || controller.signal.aborted || message.event !== CONFIG_EVENT) return;
                try {
                    const configuration = decodeConfiguration(message);
                    for (const subscriber of configurationSubscribers) {
                        subscriber.onValue(configuration);
                    }
                } catch (error) {
                    reportError(error);
                }
            },
            onerror: reportError,
        }).catch(reportError);
    } catch (error) {
        reportError(error);
    }
}

function watchConfiguration(onValue, onError) {
    const subscriber = { onValue, onError };
    configurationSubscribers.add(subscriber);
    startConfigurationStream();
    let stopped = false;
    return () => {
        if (stopped) return;
        stopped = true;
        configurationSubscribers.delete(subscriber);
        if (configurationSubscribers.size === 0 && configurationController) {
            configurationController.abort();
            configurationController = null;
        }
    };
}

export function watchNotificationSettings(onValue, onError) {
    return watchConfiguration(({ settings }) => onValue(settings), onError);
}

export function setSilenceNotifications(value) {
    return setNotificationSetting("SilenceNotifications", value);
}

export function watchSilenceNotifications(onValue, onError) {
    return watchNotificationSettings((settings) => onValue(settings.SilenceNotifications), onError);
}

export function setNotificationSetting(field, value) {
    if (!Object.hasOwn(DEFAULT_NOTIFICATION_SETTINGS, field)) throw new TypeError("Unknown notification setting.");
    if (typeof value !== "boolean") throw new TypeError(`${field} must be a boolean.`);
    return requestLastOrders(CONFIG_PATH, {
        method: "PATCH",
        body: { [API_SETTING_FIELDS[field]]: value },
    });
}

function validateAdminDeletePaused(value) {
    if (typeof value !== "boolean") throw new TypeError("paused must be a boolean.");
    return value;
}

export function ensureAdminDeleteConfig() {
    return requestLastOrders(CONFIG_PATH, { method: "GET" }).then((configuration) => {
        if (typeof configuration?.admin_delete_paused !== "boolean") {
            throw new Error("admin_delete_paused must be a boolean.");
        }
        return configuration;
    });
}

export function watchAdminDeletePaused(onValue, onError) {
    return watchConfiguration(({ adminDeletePaused }) => onValue(adminDeletePaused), onError);
}

export function setAdminDeletePaused(value) {
    validateAdminDeletePaused(value);
    return requestLastOrders(CONFIG_PATH, {
        method: "PATCH",
        body: { admin_delete_paused: value },
    });
}
