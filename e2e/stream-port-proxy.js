import net from "node:net";

for (const port of [8083, 8084]) {
    const server = net.createServer((client) => {
        const backend = net.createConnection({ host: "127.0.0.1", port: 8081 });
        client.on("error", () => backend.destroy());
        backend.on("error", () => client.destroy());
        client.pipe(backend).pipe(client);
    });
    server.listen(port, "127.0.0.1");
}
