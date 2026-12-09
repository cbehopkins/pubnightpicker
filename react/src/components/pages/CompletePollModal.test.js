// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import CompletePollModal from "./CompletePollModal";

const { authMock, requestLastOrdersMock, LastOrdersApiErrorMock } = vi.hoisted(() => {
    class MockLastOrdersApiError extends Error {
        constructor(code, message) {
            super(message);
            this.code = code;
        }
    }

    return {
        authMock: { currentUser: { uid: "signed-in-user" } },
        requestLastOrdersMock: vi.fn(),
        LastOrdersApiErrorMock: MockLastOrdersApiError,
    };
});

vi.mock("../../firebase", () => ({ auth: authMock }));
vi.mock("firebase/auth", () => ({ onAuthStateChanged: vi.fn(() => () => undefined) }));
vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: LastOrdersApiErrorMock,
    requestLastOrders: requestLastOrdersMock,
}));

vi.mock("./VenueAssignmentModal", () => {
    return {
        default: ({ title, subtitle, infoNote, footerStatusNode, confirmDisabled, onConfirm, onCancel }) => {
            return (
                <div>
                    <h1>{title}</h1>
                    <p>{subtitle}</p>
                    {infoNote && <p>{infoNote}</p>}
                    <div data-testid="footer-status">{footerStatusNode}</div>
                    <button type="button" onClick={onConfirm} disabled={confirmDisabled}>Confirm</button>
                    <button type="button" onClick={onCancel}>Cancel</button>
                </div>
            );
        },
    };
});

function createProps(overrides = {}) {
    return {
        timeoutMs: 10000,
        venueName: "The Maypole",
        venueHasFood: false,
        availableRestaurants: [],
        restaurantSource: "system",
        chosenRestaurantId: "",
        restaurantTime: "",
        onRestaurantChange: vi.fn(),
        onRestaurantTimeChange: vi.fn(),
        onConfirm: vi.fn(async () => undefined),
        onCancel: vi.fn(async () => undefined),
        ...overrides,
    };
}

describe("CompletePollModal", () => {
    beforeEach(() => {
        vi.restoreAllMocks();
        requestLastOrdersMock.mockReset();
        requestLastOrdersMock.mockImplementation(async (_path, { body }) => ({
            status: "ok",
            uid: "signed-in-user",
            request_id: body.request_id,
        }));
        vi.spyOn(crypto, "randomUUID").mockReturnValue("request-123");
    });

    afterEach(() => {
        cleanup();
        vi.useRealTimers();
    });

    it("checks Last Orders API connectivity when mounted", async () => {
        render(<CompletePollModal {...createProps()} />);

        expect(await screen.findByText("Last Orders API: Connected")).toBeInTheDocument();
        expect(requestLastOrdersMock).toHaveBeenCalledWith("api/ping", expect.objectContaining({
            body: { request_id: "request-123" },
        }));
        expect(screen.getByText(/does not confirm whether Meet notifications were processed/i)).toBeInTheDocument();
    });

    it("shows a pending state and prevents completion until the check settles", async () => {
        let resolvePing;
        requestLastOrdersMock.mockReturnValue(new Promise((resolve) => { resolvePing = resolve; }));
        const onConfirm = vi.fn(async () => undefined);

        render(<CompletePollModal {...createProps({ venueHasFood: true, onConfirm })} />);

        expect(screen.getByText("Last Orders API: Checking...")).toBeInTheDocument();
        expect(screen.getByText("This venue serves food - no separate restaurant needed.")).toBeInTheDocument();
        expect(screen.getByText(/Last Orders API check confirms connectivity only/i)).toBeInTheDocument();
        const confirmButton = screen.getByRole("button", { name: "Confirm" });
        expect(confirmButton).toBeDisabled();
        fireEvent.click(confirmButton);
        expect(onConfirm).not.toHaveBeenCalled();

        await act(async () => resolvePing({ status: "ok", uid: "signed-in-user", request_id: "request-123" }));
        expect(await screen.findByText("Last Orders API: Connected")).toBeInTheDocument();
        expect(confirmButton).toBeEnabled();
    });

    it("completes without a warning after a successful API connectivity check", async () => {
        const onConfirm = vi.fn(async () => undefined);
        const confirmSpy = vi.spyOn(window, "confirm");

        render(<CompletePollModal {...createProps({ venueHasFood: true, onConfirm })} />);
        await screen.findByText("Last Orders API: Connected");

        fireEvent.click(screen.getByRole("button", { name: "Confirm" }));

        await waitFor(() => {
            expect(onConfirm).toHaveBeenCalledTimes(1);
        });
        expect(confirmSpy).not.toHaveBeenCalled();
    });

    it("warns and cancels completion when the API connectivity check times out", async () => {
        requestLastOrdersMock.mockImplementation((_path, { signal }) => new Promise((_resolve, reject) => {
            signal.addEventListener("abort", () => reject(signal.reason), { once: true });
        }));
        vi.useFakeTimers();
        const onConfirm = vi.fn(async () => undefined);
        vi.spyOn(window, "confirm").mockReturnValue(false);

        render(<CompletePollModal {...createProps({ timeoutMs: 100, onConfirm })} />);
        await act(async () => { await vi.advanceTimersByTimeAsync(100); });
        expect(screen.getByText("Last Orders API: Timeout")).toBeInTheDocument();

        fireEvent.click(screen.getByRole("button", { name: "Confirm" }));

        expect(window.confirm).toHaveBeenCalledWith(
            "The Last Orders API connectivity check did not succeed. This check does not report whether Meet notifications were processed. Continue completing this Meet?"
        );
        expect(onConfirm).not.toHaveBeenCalled();
    });

    it("warns and allows completion when the API connectivity check errors and the user proceeds", async () => {
        requestLastOrdersMock.mockRejectedValue(new LastOrdersApiErrorMock("connection_error", "Backend unavailable."));
        const onConfirm = vi.fn(async () => undefined);
        vi.spyOn(window, "confirm").mockReturnValue(true);

        render(<CompletePollModal {...createProps({ venueHasFood: true, onConfirm })} />);
        expect(await screen.findByText("Last Orders API: Error")).toBeInTheDocument();

        fireEvent.click(screen.getByRole("button", { name: "Confirm" }));

        await waitFor(() => {
            expect(window.confirm).toHaveBeenCalledTimes(1);
            expect(onConfirm).toHaveBeenCalledTimes(1);
        });
    });

    it("asks for explicit confirmation when pub has no food and no restaurant is selected", async () => {
        const onConfirm = vi.fn(async () => undefined);
        const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(true);

        render(
            <CompletePollModal
                {...createProps({
                    venueHasFood: false,
                    chosenRestaurantId: "",
                    onConfirm,
                })}
            />
        );
        await screen.findByText("Last Orders API: Connected");

        fireEvent.click(screen.getByRole("button", { name: "Confirm" }));

        await waitFor(() => {
            expect(confirmSpy).toHaveBeenCalledTimes(1);
        });
        expect(onConfirm).toHaveBeenCalledTimes(1);
    });

    it("asks both warnings in order when the check fails and no food plan is selected", async () => {
        requestLastOrdersMock.mockRejectedValue(new LastOrdersApiErrorMock("connection_error", "Backend unavailable."));
        const onConfirm = vi.fn(async () => undefined);
        const confirmSpy = vi.spyOn(window, "confirm")
            .mockReturnValueOnce(true)
            .mockReturnValueOnce(false);

        render(
            <CompletePollModal
                {...createProps({
                    venueHasFood: false,
                    chosenRestaurantId: "",
                    onConfirm,
                })}
            />
        );
        await screen.findByText("Last Orders API: Error");

        fireEvent.click(screen.getByRole("button", { name: "Confirm" }));

        await waitFor(() => {
            expect(confirmSpy).toHaveBeenCalledTimes(2);
        });

        expect(confirmSpy).toHaveBeenNthCalledWith(
            1,
            "The Last Orders API connectivity check did not succeed. This check does not report whether Meet notifications were processed. Continue completing this Meet?"
        );
        expect(confirmSpy).toHaveBeenNthCalledWith(
            2,
            "This venue does not serve food and no restaurant is selected. Do you want to complete this poll without a food plan?"
        );
        expect(onConfirm).not.toHaveBeenCalled();
    });

});
