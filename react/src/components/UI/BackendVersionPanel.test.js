// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { getDocFromServerMock } = vi.hoisted(() => ({ getDocFromServerMock: vi.fn() }));
vi.mock("../../firebase", () => ({ db: {}, auth: {} }));
vi.mock("firebase/firestore", () => ({ doc: vi.fn(() => "deployment"), getDocFromServer: getDocFromServerMock }));

import BackendVersionPanel from "./BackendVersionPanel";

const identity = { tag: "release-v1.2.3", commit: "0123456789abcdef0123456789abcdef01234567" };
const response = (data = { ...identity, build: "release", modified: false }) => ({ ok: true, json: async () => data });

beforeEach(() => {
    getDocFromServerMock.mockReset();
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response()));
    vi.stubEnv("VITE_BUILD_TAG", "frontend-v1.2.3");
    vi.stubEnv("VITE_BUILD_COMMIT", identity.commit);
});

afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

describe("backend version diagnostics", () => {
    it("shows the running API identity without reading an expected Firestore identity", async () => {
        render(<BackendVersionPanel />);
        expect(await screen.findByText("Connected (release build)")).toBeInTheDocument();
        expect(screen.getByText("Frontend").parentElement).toHaveTextContent("frontend-v1.2.3");
        expect(screen.getByText("Running backend").parentElement).toHaveTextContent(identity.tag);
        expect(screen.getByText("Running backend").parentElement).toHaveTextContent(identity.commit);
        expect(fetch).toHaveBeenCalledWith("http://localhost:8081/api/version", expect.objectContaining({ method: "GET", cache: "no-store", credentials: "omit" }));
        expect(getDocFromServerMock).not.toHaveBeenCalled();
        expect(screen.queryByText("Expected backend")).not.toBeInTheDocument();
        expect(screen.queryByText("Match")).not.toBeInTheDocument();
        expect(screen.queryByText("Mismatch")).not.toBeInTheDocument();
    });

    it("refreshes the running API identity", async () => {
        const refreshedIdentity = { ...identity, commit: "fedcba9876543210fedcba9876543210fedcba98" };
        fetch.mockResolvedValueOnce(response(identity)).mockResolvedValueOnce(response(refreshedIdentity));
        render(<BackendVersionPanel />);
        await waitFor(() => expect(screen.getByText("Running backend").parentElement).toHaveTextContent(identity.commit));
        fireEvent.click(screen.getByRole("button", { name: "Refresh versions" }));
        await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
        await waitFor(() => expect(screen.getByText("Running backend").parentElement).toHaveTextContent(refreshedIdentity.commit));
        expect(getDocFromServerMock).not.toHaveBeenCalled();
    });

    it("preserves network errors from the version endpoint", async () => {
        fetch.mockRejectedValueOnce(new Error("offline"));
        render(<BackendVersionPanel />);
        expect(await screen.findByText("Backend not responding, or the browser blocked the request.")).toBeInTheDocument();
    });

    it("keeps known fields visible when build metadata is incomplete", async () => {
        fetch.mockResolvedValueOnce(response({ tag: "", commit: identity.commit }));
        render(<BackendVersionPanel />);
        await screen.findByText("Running backend version is incomplete or invalid.");
        expect(screen.getByText("Running backend").parentElement).toHaveTextContent(identity.commit);
        expect(screen.getByText("Running backend version is incomplete or invalid.")).toBeInTheDocument();
    });

    it("reports unknown when the backend request stalls", async () => {
        vi.useFakeTimers();
        fetch.mockReturnValueOnce(new Promise(() => { }));
        render(<BackendVersionPanel timeoutMs={100} />);
        await act(async () => { await vi.advanceTimersByTimeAsync(100); });
        expect(screen.getByText("Backend version check timed out.")).toBeInTheDocument();
        expect(fetch.mock.calls[0][1].signal.aborted).toBe(true);
    });

    it("identifies a connected development build", async () => {
        fetch.mockResolvedValueOnce(response({ tag: "", commit: identity.commit, build: "development", modified: true }));
        render(<BackendVersionPanel />);
        expect(await screen.findByText("Connected (development build)")).toBeInTheDocument();
        expect(screen.getByText("Running backend").parentElement).toHaveTextContent(identity.commit);
        expect(screen.getByText("Running backend").parentElement).toHaveTextContent("Working tree at build: Modified");
        expect(screen.queryByText("Running backend version is incomplete or invalid.")).not.toBeInTheDocument();
        expect(getDocFromServerMock).not.toHaveBeenCalled();
    });

    it("distinguishes an HTTP response without the endpoint from a network failure", async () => {
        fetch.mockResolvedValueOnce({ ok: false, status: 404 });
        render(<BackendVersionPanel />);
        expect(await screen.findByText("Backend responded with HTTP 404; version endpoint unavailable.")).toBeInTheDocument();
    });
});
