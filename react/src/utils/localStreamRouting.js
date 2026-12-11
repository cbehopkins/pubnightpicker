const applicationStreams = [
    "/api/permissions/stream",
    "/api/users/public-profiles/stream",
    "/api/venues/stream",
];

export function localStreamURL(value) {
    const url = new URL(value);
    if (!url.pathname.endsWith("/stream")) return url.toString();
    if (url.protocol !== "http:" || !["localhost", "127.0.0.1", "[::1]"].includes(url.hostname)) {
        throw new Error("Local stream routing requires a loopback HTTP backend.");
    }
    url.hostname = "127.0.0.1";
    url.port = applicationStreams.some((path) => url.pathname.endsWith(path)) ? "8083" : "8084";
    return url.toString();
}
