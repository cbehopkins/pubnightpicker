import { lastOrdersApiURL } from "./lastOrdersApiURL";

const listeners = new Set();
let state = { slowReads: 0, slowWrites: 0, protocol: "unknown" };
let observing = false;

function publish(changes) {
    state = { ...state, ...changes };
    listeners.forEach((listener) => listener());
}

function observeProtocol() {
    if (observing || typeof PerformanceObserver === "undefined" || typeof PerformanceResourceTiming === "undefined") return;
    try {
        const api = new URL(lastOrdersApiURL("api/"));
        const observer = new PerformanceObserver((list) => {
            for (const entry of list.getEntries()) {
                if (!(entry instanceof PerformanceResourceTiming)) continue;
                const url = new URL(entry.name);
                if (url.origin !== api.origin || !url.pathname.startsWith(api.pathname)) continue;
                if (entry.initiatorType !== "fetch" && entry.initiatorType !== "eventsource") continue;
                publish({ protocol: entry.nextHopProtocol || "unknown" });
            }
        });
        observer.observe({ type: "resource", buffered: true });
        observing = true;
    } catch {
        observing = false;
    }
}

export function subscribeLastOrdersConnection(listener) {
    listeners.add(listener);
    observeProtocol();
    return () => listeners.delete(listener);
}

export function getLastOrdersConnection() {
    return state;
}

export function startLastOrdersRequest(method) {
    const key = method.toUpperCase() === "GET" ? "slowReads" : "slowWrites";
    let slow = false;
    const timer = setTimeout(() => {
        slow = true;
        publish({ [key]: state[key] + 1 });
    }, 10000);
    return () => {
        clearTimeout(timer);
        if (slow) {
            slow = false;
            publish({ [key]: state[key] - 1 });
        }
    };
}
