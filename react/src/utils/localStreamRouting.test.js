import net from "node:net";
import { once } from "node:events";
import { describe, expect, it, vi } from "vitest";
import { parseLocalBackend, startStreamForwarders } from "../../scripts/local-stream-proxy.js";
import { localStreamURL } from "./localStreamRouting";

describe("local stream routing", () => {
    it.each([
        ["api/permissions/stream", 8083],
        ["api/users/public-profiles/stream", 8083],
        ["api/venues/stream", 8083],
        ["api/meets/group-a/votes/stream?meet_id=one", 8084],
        ["api/chat/group/group-a/stream", 8084],
    ])("routes %s to port %i", (path, port) => {
        const url = new URL(localStreamURL(`http://localhost:8081/${path}`));
        expect(url.hostname).toBe("127.0.0.1");
        expect(url.port).toBe(String(port));
        expect(url.pathname + url.search).toBe(`/${path}`);
    });

    it("leaves ordinary API requests unchanged", () => {
        expect(localStreamURL("http://localhost:8081/api/venues?limit=10"))
            .toBe("http://localhost:8081/api/venues?limit=10");
    });

    it("rejects non-loopback stream destinations", () => {
        expect(() => localStreamURL("https://example.com/api/venues/stream")).toThrow(/loopback/);
    });
});

describe("local stream forwarders", () => {
    it("validates the backend before listening", () => {
        expect(parseLocalBackend("http://localhost:8081/base")).toEqual({ host: "localhost", port: 8081 });
        expect(parseLocalBackend("http://[::1]:8081")).toEqual({ host: "::1", port: 8081 });
        for (const url of ["https://example.com", "http://example.com", "http://127.0.0.1:8083", "http://localhost:8081/?secret=x"]) {
            expect(() => parseLocalBackend(url)).toThrow(/loopback/);
        }
    });

    it("forwards both ports and closes active connections", async () => {
        const backend = net.createServer((socket) => socket.write("snapshot"));
        backend.listen(0, "127.0.0.1");
        await once(backend, "listening");
        const forwarders = await startStreamForwarders({ host: "127.0.0.1", port: backend.address().port }, [0, 0]);
        const clients = [];
        try {
            for (const port of forwarders.ports) {
                const client = net.createConnection({ host: "127.0.0.1", port });
                clients.push(client);
                const [data] = await once(client, "data");
                expect(data.toString()).toBe("snapshot");
            }
            const closed = clients.map((client) => once(client, "close"));
            await forwarders.close();
            await Promise.all(closed);
        } finally {
            clients.forEach((client) => client.destroy());
            await new Promise((resolve) => backend.close(resolve));
        }
    });

    it("closes the first forwarder when the second port is occupied", async () => {
        const occupied = net.createServer();
        occupied.listen(0, "127.0.0.1");
        await once(occupied, "listening");
        const close = vi.spyOn(net.Server.prototype, "close");
        try {
            await expect(startStreamForwarders({ host: "127.0.0.1", port: 8081 }, [0, occupied.address().port]))
                .rejects.toThrow(/Unable to start local stream forwarders/);
            expect(close).toHaveBeenCalledOnce();
        } finally {
            close.mockRestore();
            await new Promise((resolve) => occupied.close(resolve));
        }
    });
});
