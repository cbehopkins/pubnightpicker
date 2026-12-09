import { mergeConfig } from "vite";
import { fileURLToPath } from "node:url";
import config from "./vite.config.js";

const baseConfig = config({ command: "serve", mode: "development" });
const e2eApiURL = fileURLToPath(new URL("./lastOrdersApiURL.e2e.js", import.meta.url)).replaceAll("\\", "/");

export default mergeConfig(baseConfig, {
    envDir: false,
    plugins: [{
        name: "e2e-stream-ports",
        enforce: "pre",
        resolveId(source, importer) {
            if (importer?.replaceAll("\\", "/") === e2eApiURL) return null;
            return /(^|\/)lastOrdersApiURL(?:\.js)?$/.test(source) ? e2eApiURL : null;
        },
    }],
    server: { open: false },
});
