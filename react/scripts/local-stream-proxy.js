import net from "node:net";

export function parseLocalBackend(value) {
    let url;
    try {
        url = new URL(value);
    } catch {
        throw new Error("Local stream routing requires a valid loopback HTTP backend URL.");
    }
    if (url.protocol !== "http:" || !["localhost", "127.0.0.1", "[::1]"].includes(url.hostname) ||
        url.username || url.password || url.search || url.hash || ["8083", "8084"].includes(url.port)) {
        throw new Error("Local stream routing requires a loopback HTTP backend URL outside ports 8083 and 8084.");
    }
    return { host: url.hostname.replace(/^\[|\]$/g, ""), port: Number(url.port || 80) };
}

export async function startStreamForwarders(backend, ports = [8083, 8084]) {
    const servers = [];
    const sockets = new Set();
    const close = async () => {
        for (const socket of sockets) socket.destroy();
        await Promise.all(servers.map((server) => new Promise((resolve) => server.close(resolve))));
    };

    try {
        for (const port of ports) {
            const server = net.createServer((client) => {
                const upstream = net.createConnection({ ...backend, autoSelectFamily: true });
                sockets.add(client);
                sockets.add(upstream);
                client.on("close", () => sockets.delete(client));
                upstream.on("close", () => sockets.delete(upstream));
                client.on("error", () => upstream.destroy());
                upstream.on("error", () => client.destroy());
                client.pipe(upstream).pipe(client);
            });
            await new Promise((resolve, reject) => {
                server.once("error", reject);
                server.listen(port, "127.0.0.1", () => {
                    server.off("error", reject);
                    resolve();
                });
            });
            servers.push(server);
        }
    } catch (error) {
        await close();
        throw new Error(`Unable to start local stream forwarders: ${error.message}`);
    }
    return { close, ports: servers.map((server) => server.address().port) };
}
