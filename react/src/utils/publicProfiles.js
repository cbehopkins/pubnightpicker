import { requestLastOrders } from "./lastOrdersApi";

/** @type {Map<string, Record<string, unknown>>} */
const publicProfileCache = new Map();
/** @type {Map<string, Promise<Record<string, unknown>>>} */
const publicProfileRequests = new Map();
/** @type {Map<string, number>} */
const publicProfileUidGenerations = new Map();
let publicProfileCacheGeneration = 0;

export function clearPublicProfileCache() {
    publicProfileCacheGeneration += 1;
    publicProfileCache.clear();
    publicProfileRequests.clear();
    publicProfileUidGenerations.clear();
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

    return requestPublicProfile(uid, publicProfileCacheGeneration);
}

export function refreshPublicProfile(uid) {
    if (typeof uid !== "string" || uid.length === 0) {
        return Promise.reject(new Error("Missing user UID."));
    }

    publicProfileCache.delete(uid);
    publicProfileRequests.delete(uid);
    const uidGeneration = (publicProfileUidGenerations.get(uid) ?? 0) + 1;
    publicProfileUidGenerations.set(uid, uidGeneration);
    return requestPublicProfile(uid, publicProfileCacheGeneration);
}

function requestPublicProfile(uid, cacheGeneration) {
    const uidGeneration = publicProfileUidGenerations.get(uid) ?? 0;
    const request = requestLastOrders(`/api/users/${encodeURIComponent(uid)}/public-profile`, { method: "GET" })
        .then((profile) => {
            const normalized = profile && typeof profile === "object" ? profile : {};
            if (cacheGeneration === publicProfileCacheGeneration
                && uidGeneration === (publicProfileUidGenerations.get(uid) ?? 0)) {
                publicProfileCache.set(uid, normalized);
            }
            return normalized;
        })
        .finally(() => {
            if (publicProfileRequests.get(uid) === request) {
                publicProfileRequests.delete(uid);
            }
        });
    publicProfileRequests.set(uid, request);
    return request;
}
