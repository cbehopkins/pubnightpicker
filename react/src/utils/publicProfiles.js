import { requestLastOrders } from "./lastOrdersApi";

/** @type {Map<string, Record<string, unknown>>} */
const publicProfileCache = new Map();
/** @type {Map<string, Promise<Record<string, unknown>>>} */
const publicProfileRequests = new Map();

export function clearPublicProfileCache() {
    publicProfileCache.clear();
    publicProfileRequests.clear();
}

export function selectPublicProfilePhotoUrl(profile) {
    if (!profile || typeof profile !== "object") {
        return undefined;
    }

    const customPhotoUrl = profile.customPhotoUrl;
    if (typeof customPhotoUrl === "string" && customPhotoUrl.trim().length > 0) {
        return customPhotoUrl;
    }

    const photoUrl = profile.photoUrl;
    return typeof photoUrl === "string" && photoUrl.length > 0 ? photoUrl : undefined;
}

export function getCachedPublicProfile(uid) {
    if (typeof uid !== "string" || uid.length === 0) {
        return undefined;
    }
    return publicProfileCache.get(uid);
}

export function fetchPublicProfile(uid) {
    if (typeof uid !== "string" || uid.length === 0) {
        return Promise.reject(new Error("Missing user UID."));
    }

    const cached = publicProfileCache.get(uid);
    if (cached) {
        return Promise.resolve(cached);
    }

    const pending = publicProfileRequests.get(uid);
    if (pending) {
        return pending;
    }

    const request = requestLastOrders(`/api/users/${encodeURIComponent(uid)}/public-profile`, { method: "GET" })
        .then((profile) => {
            const normalized = profile && typeof profile === "object" ? profile : {};
            publicProfileCache.set(uid, normalized);
            return normalized;
        })
        .finally(() => {
            publicProfileRequests.delete(uid);
        });
    publicProfileRequests.set(uid, request);
    return request;
}
