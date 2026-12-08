import { afterEach, describe, expect, it, vi } from "vitest";
import { getLastOrdersConnection, startLastOrdersRequest, subscribeLastOrdersConnection } from "./lastOrdersConnection";

afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
});

describe("Last Orders connection diagnostics", () => {
    it("tracks concurrent slow reads and writes until each settles", async () => {
        vi.useFakeTimers();
        const finishRead = startLastOrdersRequest("GET");
        const finishWrite = startLastOrdersRequest("PATCH");
        await vi.advanceTimersByTimeAsync(9999);
        expect(getLastOrdersConnection()).toMatchObject({ slowReads: 0, slowWrites: 0 });
        await vi.advanceTimersByTimeAsync(1);
        expect(getLastOrdersConnection()).toMatchObject({ slowReads: 1, slowWrites: 1 });
        finishWrite();
        expect(getLastOrdersConnection()).toMatchObject({ slowReads: 1, slowWrites: 0 });
        finishRead();
        finishRead();
        expect(getLastOrdersConnection()).toMatchObject({ slowReads: 0, slowWrites: 0 });
    });

    it("observes only API resource protocols and treats missing timing as unknown", () => {
        vi.stubEnv("VITE_LAST_ORDERS_API_BASE_URL", "http://localhost:8081");
        let callback;
        class ResourceTiming {
            constructor(name, initiatorType, nextHopProtocol) {
                this.name = name;
                this.initiatorType = initiatorType;
                this.nextHopProtocol = nextHopProtocol;
            }
        }
        vi.stubGlobal("PerformanceResourceTiming", ResourceTiming);
        vi.stubGlobal("PerformanceObserver", class {
            constructor(handler) { callback = handler; }
            observe() {}
        });
        const unsubscribe = subscribeLastOrdersConnection(() => {});
        const emit = (...entries) => callback({ getEntries: () => entries });
        emit(new ResourceTiming("http://localhost:8081/api/version", "fetch", "h2"));
        expect(getLastOrdersConnection().protocol).toBe("h2");
        emit(new ResourceTiming("https://other.example/api/version", "fetch", "http/1.1"));
        expect(getLastOrdersConnection().protocol).toBe("h2");
        emit(new ResourceTiming("http://localhost:8081/api/version", "fetch", ""));
        expect(getLastOrdersConnection().protocol).toBe("unknown");
        unsubscribe();
    });
});
