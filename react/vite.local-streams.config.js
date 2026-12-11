import { fileURLToPath } from "node:url";
import { loadEnv, mergeConfig } from "vite";
import config from "./vite.config.js";
import { parseLocalBackend, startStreamForwarders } from "./scripts/local-stream-proxy.js";

const localApiURL = fileURLToPath(new URL("./lastOrdersApiURL.local.js", import.meta.url)).replaceAll("\\", "/");

export default ({ command, mode }) => {
    if (command !== "serve") throw new Error("Local stream routing is only available in the Vite development server.");
    const env = loadEnv(mode, process.cwd(), "VITE_");
    const backend = parseLocalBackend(env.VITE_LAST_ORDERS_API_BASE_URL || "http://localhost:8081");
    return mergeConfig(config({ command, mode }), {
        plugins: [{
            name: "local-stream-ports",
            enforce: "pre",
            resolveId(source, importer) {
                if (importer?.replaceAll("\\", "/") === localApiURL) return null;
                return /(^|\/)lastOrdersApiURL(?:\.js)?$/.test(source) ? localApiURL : null;
            },
            async configureServer(server) {
                const forwarders = await startStreamForwarders(backend);
                server.httpServer.once("close", () => { void forwarders.close(); });
            },
        }],
    });
};
