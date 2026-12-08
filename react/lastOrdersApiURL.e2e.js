import { lastOrdersApiURL as applicationApiURL } from "./src/utils/lastOrdersApiURL.js";

export { LastOrdersApiError } from "./src/utils/lastOrdersApiURL.js";

export function lastOrdersApiURL(path, query = null) {
    const url = new URL(applicationApiURL(path, query));
    if (!url.pathname.endsWith("/stream")) return url.toString();
    if (url.origin !== "http://127.0.0.1:8081") {
        throw new Error("E2E stream routing requires the local Last Orders backend.");
    }
    const applicationStreams = ["/api/permissions/stream", "/api/users/public-profiles/stream", "/api/venues/stream"];
    url.port = applicationStreams.includes(url.pathname) ? "8083" : "8084";
    return url.toString();
}
