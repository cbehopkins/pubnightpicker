import { lastOrdersApiURL as applicationApiURL } from "./src/utils/lastOrdersApiURL.js";
import { localStreamURL } from "./src/utils/localStreamRouting.js";

export { LastOrdersApiError } from "./src/utils/lastOrdersApiURL.js";

export function lastOrdersApiURL(path, query = null) {
    return localStreamURL(applicationApiURL(path, query));
}
