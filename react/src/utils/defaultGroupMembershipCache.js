const CACHE_VERSION = 1;
const CACHE_TTL_MS = 30 * 24 * 60 * 60 * 1000;
const CACHE_PREFIX = "pubnightpicker:group-membership:v1";

function cacheKey(uid, groupId) {
    if (typeof uid !== "string" || !uid || typeof groupId !== "string" || !groupId) return null;
    return `${CACHE_PREFIX}:${encodeURIComponent(uid)}:${encodeURIComponent(groupId)}`;
}

function browserStorage() {
    try {
        return globalThis.localStorage ?? null;
    } catch {
        return null;
    }
}

export function hasFreshGroupMembership(uid, groupId, now = Date.now()) {
    const key = cacheKey(uid, groupId);
    const storage = browserStorage();
    if (!key || !storage) return false;

    try {
        const raw = storage.getItem(key);
        if (!raw) return false;
        let entry;
        try {
            entry = JSON.parse(raw);
        } catch {
            storage.removeItem(key);
            return false;
        }
        if (entry?.version !== CACHE_VERSION || !Number.isFinite(entry?.succeededAt)) {
            storage.removeItem(key);
            return false;
        }
        const age = now - entry.succeededAt;
        if (age < 0 || age >= CACHE_TTL_MS) {
            storage.removeItem(key);
            return false;
        }
        return true;
    } catch {
        return false;
    }
}

export function rememberGroupMembership(uid, groupId, now = Date.now()) {
    const key = cacheKey(uid, groupId);
    const storage = browserStorage();
    if (!key || !storage) return false;

    try {
        storage.setItem(key, JSON.stringify({ version: CACHE_VERSION, succeededAt: now }));
        return true;
    } catch {
        return false;
    }
}

export function forgetGroupMembership(uid, groupId) {
    const key = cacheKey(uid, groupId);
    const storage = browserStorage();
    if (!key || !storage) return;

    try {
        storage.removeItem(key);
    } catch {
        // Storage is an optimization; failure to clear it must not affect authorization.
    }
}
