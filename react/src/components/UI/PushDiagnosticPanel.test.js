// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { authMock, requestLastOrdersMock } = vi.hoisted(() => ({
    authMock: { currentUser: { uid: "admin-user" } },
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("../../firebase", () => ({ auth: authMock }));
vi.mock("firebase/auth", () => ({
    onAuthStateChanged: vi.fn((_auth, listener) => {
        listener(authMock.currentUser);
        return () => { };
    }),
}));
vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {
        constructor(code, message) {
            super(message);
            this.code = code;
        }
    },
    requestLastOrders: requestLastOrdersMock,
}));

import PushDiagnosticPanel from "./PushDiagnosticPanel";

const requestID = "bca1207e-0519-4512-b9b5-c1b8a1d6fd00";

beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(crypto, "randomUUID").mockReturnValue(requestID);
    requestLastOrdersMock.mockReset();
    requestLastOrdersMock.mockResolvedValue({ status: "accepted" });
});

afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.restoreAllMocks();
});

describe("PushDiagnosticPanel", () => {
    it("counts down, reports pending, and explains that acceptance is not display", async () => {
        let finishRequest;
        requestLastOrdersMock.mockReturnValue(new Promise((resolve) => { finishRequest = resolve; }));
        render(<PushDiagnosticPanel />);

        fireEvent.click(screen.getByRole("button", { name: "Send Push To Me" }));
        expect(screen.getByRole("button", { name: "Sending in 5..." })).toBeDisabled();

        await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
        expect(screen.getByRole("button", { name: "Sending..." })).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("Sending push diagnostic");
        expect(requestLastOrdersMock).toHaveBeenCalledWith("api/diagnostics/push", expect.objectContaining({
            body: { request_id: requestID },
            method: "POST",
            signal: expect.any(AbortSignal),
        }));

        await act(async () => { finishRequest({ status: "accepted" }); });
        expect(screen.getByRole("status")).toHaveTextContent("Push service accepted at least one endpoint request");
        expect(screen.getByRole("status")).toHaveTextContent("does not confirm that a browser displayed it");
        expect(screen.getByRole("button", { name: "Send Push To Me" })).toBeEnabled();
    });

    it.each([
        ["suppressed", "Push diagnostics were suppressed by notification settings. No push request was sent."],
        ["no_endpoints", "No eligible push endpoints are registered for your account."],
    ])("distinguishes the %s outcome", async (status, message) => {
        requestLastOrdersMock.mockResolvedValue({ status });
        render(<PushDiagnosticPanel preSendDelaySeconds={0} />);

        await act(async () => {
            fireEvent.click(screen.getByRole("button", { name: "Send Push To Me" }));
            await Promise.resolve();
        });

        expect(screen.getByRole("status")).toHaveTextContent(message);
        expect(screen.getByRole("button", { name: "Send Push To Me" })).toBeEnabled();
    });

    it("times out with an uncertain-outcome warning and allows retry", async () => {
        requestLastOrdersMock.mockImplementation((_path, { signal }) => new Promise((_resolve, reject) => {
            signal.addEventListener("abort", () => reject(signal.reason), { once: true });
        }));
        render(<PushDiagnosticPanel timeoutMs={100} preSendDelaySeconds={0} />);

        fireEvent.click(screen.getByRole("button", { name: "Send Push To Me" }));
        await act(async () => { await vi.advanceTimersByTimeAsync(100); });
        expect(screen.getByRole("status")).toHaveTextContent("The outcome is unknown; retrying could send another test push.");
        expect(screen.getByRole("button", { name: "Retry Push Test" })).toBeEnabled();

        requestLastOrdersMock.mockResolvedValue({ status: "accepted" });
        await act(async () => {
            fireEvent.click(screen.getByRole("button", { name: "Retry Push Test" }));
            await Promise.resolve();
        });
        expect(screen.getByRole("status")).toHaveTextContent("does not confirm that a browser displayed it");
        expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
    });

    it("shows service failure and lets the administrator retry", async () => {
        requestLastOrdersMock.mockRejectedValueOnce(new Error("Push diagnostics are temporarily unavailable."));
        render(<PushDiagnosticPanel preSendDelaySeconds={0} />);

        await act(async () => {
            fireEvent.click(screen.getByRole("button", { name: "Send Push To Me" }));
            await Promise.resolve();
        });
        expect(screen.getByRole("status")).toHaveTextContent("Unable to complete the push diagnostic. Please try again.");
        expect(screen.getByRole("button", { name: "Retry Push Test" })).toBeEnabled();

        requestLastOrdersMock.mockResolvedValue({ status: "no_endpoints" });
        await act(async () => {
            fireEvent.click(screen.getByRole("button", { name: "Retry Push Test" }));
            await Promise.resolve();
        });
        expect(screen.getByRole("status")).toHaveTextContent("No eligible push endpoints");
    });
});