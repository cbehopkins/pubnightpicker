import { afterEach, describe, expect, it, vi } from "vitest";
import { requestLastOrders, streamLastOrders } from "./lastOrdersApi";

const { authMock, fetchEventSourceMock } = vi.hoisted(() => ({
    authMock: { currentUser: null },
    fetchEventSourceMock: vi.fn(),
}));

vi.mock("../firebase", () => ({ auth: authMock }));
vi.mock("@microsoft/fetch-event-source", () => ({ fetchEventSource: fetchEventSourceMock }));

afterEach(() => {
    authMock.currentUser = null;
    fetchEventSourceMock.mockReset();
    vi.unstubAllGlobals();
});

describe("streamLastOrders", () => {
    it("does not start while hidden and restarts once without duplicate callbacks on return", async () => {
        let visibilityState = "hidden";
        vi.stubGlobal("document", {
            visibilityState,
            addEventListener: vi.fn((eventName, listener) => {
                document.listener = listener;
            }),
            removeEventListener: vi.fn(),
        });
        fetchEventSourceMock.mockImplementation((_url, options) => {
            options.onmessage?.({ event: "permissions", data: "{}" });
            return Promise.resolve();
        });
        const onmessage = vi.fn();

        await streamLastOrders("api/permissions/stream", {
            allowAnonymous: true,
            signal: new AbortController().signal,
            onmessage,
        });

        expect(fetchEventSourceMock).not.toHaveBeenCalled();

        visibilityState = "visible";
        document.visibilityState = "visible";
        document.listener();

        expect(fetchEventSourceMock).toHaveBeenCalledOnce();
    });

    it("allows an anonymous stream when optional authentication is enabled", async () => {
        let capturedOptions;
        fetchEventSourceMock.mockImplementation((_url, options) => {
            capturedOptions = options;
        });
        const fetchMock = vi.fn(async () => new Response("", { status: 200 }));
        vi.stubGlobal("fetch", fetchMock);

        await streamLastOrders("api/meets/group-a/open/stream", {
            allowAnonymous: true,
            signal: new AbortController().signal,
        });
        await capturedOptions.fetch("http://localhost:8081/api/meets/group-a/open/stream", {});

        expect(fetchMock).toHaveBeenCalledOnce();
        expect(new Headers(fetchMock.mock.calls[0][1].headers).has("Authorization")).toBe(false);
    });

    it("refreshes the bearer token for reconnects and preserves the SSE cursor", async () => {
        let capturedOptions;
        fetchEventSourceMock.mockImplementation((_url, options) => {
            capturedOptions = options;
        });
        const user = {
            uid: "user-1",
            getIdToken: vi.fn()
                .mockResolvedValueOnce("token-1")
                .mockResolvedValueOnce("token-2"),
        };
        authMock.currentUser = user;
        const fetchMock = vi.fn(async () => new Response("", { status: 200 }));
        vi.stubGlobal("fetch", fetchMock);

        await streamLastOrders("api/meets/group-a/open/stream", { signal: new AbortController().signal });
        await capturedOptions.fetch("http://localhost:8081/api/meets/group-a/open/stream", {
            headers: new Headers({ "Last-Event-ID": "cursor-1" }),
        });
        await capturedOptions.fetch("http://localhost:8081/api/meets/group-a/open/stream", {
            headers: new Headers({ "Last-Event-ID": "cursor-2" }),
        });

        expect(fetchEventSourceMock).toHaveBeenCalledWith(
            expect.stringContaining("/api/meets/group-a/open/stream"),
            expect.objectContaining({ openWhenHidden: true }),
        );
        expect(user.getIdToken).toHaveBeenCalledTimes(2);
        expect(new Headers(fetchMock.mock.calls[0][1].headers).get("Authorization")).toBe("Bearer token-1");
        expect(new Headers(fetchMock.mock.calls[0][1].headers).get("Last-Event-ID")).toBe("cursor-1");
        expect(new Headers(fetchMock.mock.calls[1][1].headers).get("Authorization")).toBe("Bearer token-2");
        expect(new Headers(fetchMock.mock.calls[1][1].headers).get("Last-Event-ID")).toBe("cursor-2");
    });

    it("does not send a token after the authenticated session changes", async () => {
        let capturedOptions;
        fetchEventSourceMock.mockImplementation((_url, options) => {
            capturedOptions = options;
        });
        authMock.currentUser = {
            uid: "user-1",
            getIdToken: async () => {
                authMock.currentUser = { uid: "user-2", getIdToken: vi.fn() };
                return "stale-token";
            },
        };
        const fetchMock = vi.fn();
        vi.stubGlobal("fetch", fetchMock);
        await streamLastOrders("api/meets/group-a/open/stream", { signal: new AbortController().signal });

        await expect(capturedOptions.fetch("http://localhost:8081/api/meets/group-a/open/stream", {}))
            .rejects.toMatchObject({ code: "signed_out" });
        expect(fetchMock).not.toHaveBeenCalled();
    });
});

describe("requestLastOrders", () => {
    it("allows anonymous public reads without an Authorization header", async () => {
        const fetchMock = vi.fn(async () => new Response(JSON.stringify({ meets: [], next_cursor: null }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
        }));
        vi.stubGlobal("fetch", fetchMock);

        await expect(requestLastOrders("api/meets/group-a/past", {
            method: "GET",
            allowAnonymous: true,
        })).resolves.toEqual({ meets: [], next_cursor: null });

        expect(fetchMock).toHaveBeenCalledOnce();
        expect(new Headers(fetchMock.mock.calls[0][1].headers).has("Authorization")).toBe(false);
    });

    it("rejoins and retries once after an explicit membership denial", async () => {
        authMock.currentUser = { uid: "user-1", getIdToken: vi.fn().mockResolvedValue("token") };
        const fetchMock = vi.fn()
            .mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: "group_membership_required" } }), {
                status: 403,
                headers: { "Content-Type": "application/json" },
            }))
            .mockResolvedValueOnce(new Response(null, { status: 204 }))
            .mockResolvedValueOnce(new Response(null, { status: 204 }));
        vi.stubGlobal("fetch", fetchMock);

        await expect(requestLastOrders("/api/meet/meet-a/attendance/any", {
            method: "DELETE",
            groupId: "group-a",
        })).resolves.toBeUndefined();

        expect(fetchMock).toHaveBeenCalledTimes(3);
        expect(fetchMock.mock.calls.map(([url]) => new URL(url).pathname)).toEqual([
            "/api/meet/meet-a/attendance/any",
            "/api/groups/group-a/members/user-1",
            "/api/meet/meet-a/attendance/any",
        ]);
    });

    it("does not rejoin after a generic permission denial", async () => {
        authMock.currentUser = { uid: "user-1", getIdToken: vi.fn().mockResolvedValue("token") };
        const fetchMock = vi.fn(async () => new Response(JSON.stringify({ error: { code: "forbidden" } }), {
            status: 403,
            headers: { "Content-Type": "application/json" },
        }));
        vi.stubGlobal("fetch", fetchMock);

        await expect(requestLastOrders("/api/meet/meet-a/attendance/any", {
            method: "DELETE",
            groupId: "group-a",
        })).rejects.toMatchObject({ code: "forbidden" });
        expect(fetchMock).toHaveBeenCalledOnce();
    });
});
