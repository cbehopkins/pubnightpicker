import { requestLastOrders } from "../utils/lastOrdersApi";

const WEB_PUSH_SW_PATH = import.meta.env.DEV ? "/dev-sw.js?dev-sw" : "/sw.js";
/**
 * @param {null} value
 */
function parseBooleanEnv(value) {
    if (value === undefined || value === null) {
        return false;
    }
    const normalized = String(value)
        .trim()
        .replace(/^['"]|['"]$/g, "")
        .toLowerCase();
    return normalized === "true";
}

const FEATURE_ENABLED = parseBooleanEnv(import.meta.env.VITE_ENABLE_WEB_PUSH);
const PUBLIC_VAPID_KEY = import.meta.env.VITE_WEB_PUSH_PUBLIC_KEY || "";
const signingOutUsers = new Set();
const pendingRegistrations = new Map();
const pendingSubscriptions = new Map();
const pendingEndpointRequests = new Map();
const SIGN_OUT_CLEANUP_TIMEOUT_MS = 10_000;

function supportsWebPush() {
    return (
        typeof window !== "undefined" &&
        "serviceWorker" in navigator &&
        "PushManager" in window &&
        "Notification" in window
    );
}

/**
 * @param {string} endpoint
 */
function hashEndpoint(endpoint) {
    let hash = 2166136261;
    for (let index = 0; index < endpoint.length; index += 1) {
        hash ^= endpoint.charCodeAt(index);
        hash +=
            (hash << 1) + (hash << 4) + (hash << 7) + (hash << 8) + (hash << 24);
    }
    return `ep_${(hash >>> 0).toString(16)}`;
}

/**
 * @param {string | any[]} value
 */
function decodeBase64Url(value) {
    const padding = "=".repeat((4 - (value.length % 4)) % 4);
    const normalized = (value + padding).replace(/-/g, "+").replace(/_/g, "/");
    const raw = window.atob(normalized);
    const output = new Uint8Array(raw.length);
    for (let index = 0; index < raw.length; index += 1) {
        output[index] = raw.charCodeAt(index);
    }
    return output;
}

/**
 * @param {PushSubscription} subscription
 * @param {string | any[] | Uint8Array<ArrayBuffer>} vapidKey
 */
function subscriptionUsesVapidKey(subscription, vapidKey) {
    const applicationServerKey = subscription.options?.applicationServerKey;
    if (!applicationServerKey) {
        return false;
    }

    const currentKey = new Uint8Array(applicationServerKey);
    return (
        currentKey.length === vapidKey.length &&
        currentKey.every((value, index) => value === vapidKey[index])
    );
}

/**
 * @param {PushSubscription} subscription
 */
function subscriptionKeys(subscription) {
    const json = subscription.toJSON();
    return {
        endpoint: subscription.endpoint,
        p256dh: json.keys?.p256dh || null,
        auth: json.keys?.auth || null,
    };
}

async function ensureRegistration() {
    /** @type {RegistrationOptions | undefined} */
    const registrationOptions = import.meta.env.DEV
        ? { type: /** @type {const} */ ("module") }
        : undefined;
    return navigator.serviceWorker.register(WEB_PUSH_SW_PATH, registrationOptions);
}

async function getCurrentSubscription() {
    const registration = await ensureRegistration();
    return registration.pushManager.getSubscription();
}

async function subscribeCurrentBrowser() {
    if (!PUBLIC_VAPID_KEY) {
        throw new Error("Missing VITE_WEB_PUSH_PUBLIC_KEY");
    }
    const registration = await ensureRegistration();
    const existing = await registration.pushManager.getSubscription();
    if (existing) {
        return existing;
    }
    return registration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: decodeBase64Url(PUBLIC_VAPID_KEY),
    });
}

async function subscribeForUser(uid) {
    if (signingOutUsers.has(uid)) {
        throw new Error("Push registration was cancelled because sign-out started");
    }
    const subscriptionRequest = subscribeCurrentBrowser();
    let requests = pendingSubscriptions.get(uid);
    if (!requests) {
        requests = new Set();
        pendingSubscriptions.set(uid, requests);
    }
    requests.add(subscriptionRequest);
    try {
        return await subscriptionRequest;
    } finally {
        requests.delete(subscriptionRequest);
        if (requests.size === 0) {
            pendingSubscriptions.delete(uid);
        }
    }
}

/**
 * @param {any} uid
 * @param {PushSubscription} subscription
 */
async function registerEndpoint(uid, subscription) {
    if (signingOutUsers.has(uid)) {
        throw new Error("Push registration was cancelled because sign-out started");
    }
    const { endpoint, p256dh, auth } = subscriptionKeys(subscription);
    const endpointId = hashEndpoint(endpoint);
    const request = requestLastOrders(
        `/api/users/${encodeURIComponent(uid)}/push-endpoints`,
        {
            method: "PUT",
            body: {
                endpoint,
                p256dh,
                auth,
                user_agent: navigator.userAgent || "",
                platform: navigator.platform || "",
                app_version: import.meta.env.VITE_APP_VERSION || "",
            },
        },
    );
    let requests = pendingEndpointRequests.get(uid);
    if (!requests) {
        requests = new Set();
        pendingEndpointRequests.set(uid, requests);
    }
    requests.add(request);
    let result;
    try {
        result = await request;
    } finally {
        requests.delete(request);
        if (requests.size === 0) {
            pendingEndpointRequests.delete(uid);
        }
    }
    return result?.endpoint_id || endpointId;
}

export function webPushStatus() {
    return {
        featureEnabled: FEATURE_ENABLED,
        supported: supportsWebPush(),
        permission:
            typeof Notification === "undefined" ? "unsupported" : Notification.permission,
    };
}

/**
 * @param {string} uid
 * @param {boolean} enabled
 */
export async function setWebPushPreference(uid, enabled) {
    await requestLastOrders(`/api/users/${encodeURIComponent(uid)}/private-profile`, {
        method: "PATCH",
        body: {
            webPushEnabled: enabled,
        },
    });
}

/**
 * @param {string} uid
 * @param {unknown} pollId
 * @param {boolean} muted
 */
export async function setEventChatMuted(uid, pollId, muted) {
    if (!uid || typeof pollId !== "string" || !pollId) {
        throw new Error("Missing uid or pollId for event chat mute preference");
    }

    await requestLastOrders(
        `/api/users/${encodeURIComponent(uid)}/push-preferences/muted-meets/${encodeURIComponent(pollId)}`,
        { method: muted ? "PUT" : "DELETE" },
    );
}

/**
 * @param {string} uid
 * @param {boolean} muted
 */
export async function setGlobalChatMuted(uid, muted) {
    if (!uid) {
        throw new Error("Missing uid for global chat mute preference");
    }

    await requestLastOrders(`/api/users/${encodeURIComponent(uid)}/private-profile`, {
        method: "PATCH",
        body: { pushPreferences: { globalChat: !muted } },
    });
}

/**
 * @param {any} uid
 */
export async function enableWebPush(uid) {
    const pending = pendingRegistrations.get(uid);
    if (pending) {
        return pending;
    }
    const registration = enableWebPushForUser(uid);
    pendingRegistrations.set(uid, registration);
    try {
        return await registration;
    } finally {
        if (pendingRegistrations.get(uid) === registration) {
            pendingRegistrations.delete(uid);
        }
    }
}

async function enableWebPushForUser(uid) {
    if (!FEATURE_ENABLED) {
        throw new Error("Web push is disabled by feature flag");
    }
    if (!supportsWebPush()) {
        throw new Error("This browser does not support web push");
    }
    let subscription;
    const permission = await Notification.requestPermission();
    if (permission !== "granted") {
        throw new Error("Notification permission denied");
    }
    if (signingOutUsers.has(uid)) {
        throw new Error("Push registration was cancelled because sign-out started");
    }
    subscription = await subscribeForUser(uid);
    if (signingOutUsers.has(uid)) {
        throw new Error("Push registration was cancelled because sign-out started");
    }
    const endpointId = await registerEndpoint(uid, subscription);
    if (signingOutUsers.has(uid)) {
        throw new Error("Push registration was cancelled because sign-out started");
    }
    await setWebPushPreference(uid, true);
    return { endpointId };
}

export async function preparePushSignOut(uid) {
    if (!uid) {
        return { endpointId: null };
    }
    signingOutUsers.add(uid);
    const pending = [
        ...(pendingSubscriptions.get(uid) || []),
        ...(pendingEndpointRequests.get(uid) || []),
    ];
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), SIGN_OUT_CLEANUP_TIMEOUT_MS);
    const timedOut = new Promise((_, reject) => {
        controller.signal.addEventListener(
            "abort",
            () => reject(new Error("Timed out while cleaning up this browser's push subscription")),
            { once: true },
        );
    });
    try {
        if (pending.length > 0) {
            await Promise.race([Promise.allSettled(pending), timedOut]);
        }
        return await Promise.race([
            deactivateCurrentWebPushEndpoint(uid, {
                unsubscribe: true,
                disablePreference: false,
                signal: controller.signal,
            }),
            timedOut,
        ]);
    } catch (error) {
        if (controller.signal.aborted) {
            throw new Error("Timed out while cleaning up this browser's push subscription");
        }
        throw error;
    } finally {
        clearTimeout(timeout);
    }
}

export function releasePushSignOut(uid) {
    signingOutUsers.delete(uid);
}

/**
 * @param {string} uid
 * @param {{ unsubscribe?: boolean, disablePreference?: boolean, signal?: AbortSignal }} [options]
 */
export async function deactivateCurrentWebPushEndpoint(uid, { unsubscribe = false, disablePreference = true, signal } = {}) {
    if (!supportsWebPush()) {
        if (disablePreference) {
            await setWebPushPreference(uid, false);
        }
        return { endpointId: null };
    }
    const subscription = await getCurrentSubscription();
    if (!subscription) {
        if (disablePreference) {
            await setWebPushPreference(uid, false);
        }
        return { endpointId: null };
    }
    const { endpoint } = subscriptionKeys(subscription);
    const endpointId = hashEndpoint(endpoint);
    await requestLastOrders(
        `/api/users/${encodeURIComponent(uid)}/push-endpoints/${endpointId}`,
        { method: "DELETE", signal },
    );
    if (unsubscribe) {
        const unsubscribed = await subscription.unsubscribe();
        if (!unsubscribed) {
            throw new Error("This browser could not unsubscribe from web push");
        }
    }
    if (disablePreference) {
        await setWebPushPreference(uid, false);
    }
    return { endpointId };
}

/**
 * @param {any} uid
 */
export async function touchCurrentWebPushEndpoint(uid) {
    if (!FEATURE_ENABLED || !supportsWebPush()) {
        return false;
    }
    if (signingOutUsers.has(uid)) {
        return false;
    }
    const registration = await ensureRegistration();
    let subscription = await registration.pushManager.getSubscription();
    if (!subscription) {
        return false;
    }

    if (!PUBLIC_VAPID_KEY) {
        throw new Error("Missing VITE_WEB_PUSH_PUBLIC_KEY");
    }

    const configuredKey = decodeBase64Url(PUBLIC_VAPID_KEY);
    if (!subscriptionUsesVapidKey(subscription, configuredKey)) {
        const oldEndpointId = hashEndpoint(subscription.endpoint);
        await requestLastOrders(
            `/api/users/${encodeURIComponent(uid)}/push-endpoints/${oldEndpointId}`,
            { method: "DELETE" },
        );

        const unsubscribed = await subscription.unsubscribe();
        if (!unsubscribed) {
            throw new Error("Failed to unsubscribe VAPID subscription using the previous key");
        }

        subscription = await registration.pushManager.subscribe({
            userVisibleOnly: true,
            applicationServerKey: configuredKey,
        });
        await registerEndpoint(uid, subscription);
        return true;
    }

    await registerEndpoint(uid, subscription);
    return true;
}

export async function hasCurrentWebPushSubscription() {
    if (!FEATURE_ENABLED || !supportsWebPush()) {
        return false;
    }
    const subscription = await getCurrentSubscription();
    return Boolean(subscription);
}

export async function registerPushServiceWorker() {
    if (!FEATURE_ENABLED || !supportsWebPush()) {
        return null;
    }
    return ensureRegistration();
}
