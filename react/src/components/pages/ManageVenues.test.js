// @vitest-environment jsdom

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { venuesStateMock, roleMock, deleteVenueMock, notifyErrorMock, requestLastOrdersMock } = vi.hoisted(() => ({
    venuesStateMock: vi.fn(),
    roleMock: vi.fn(),
    deleteVenueMock: vi.fn(),
    notifyErrorMock: vi.fn(),
    requestLastOrdersMock: vi.fn(),
}));

vi.mock("react-router-dom", () => ({
    NavLink: ({ children, to, ...props }) => <a href={to} {...props}>{children}</a>,
}));
vi.mock("../../hooks/useVenues", () => ({ useVenuesState: venuesStateMock }));
vi.mock("../../hooks/useRole", () => ({ default: roleMock }));
vi.mock("../../dbtools/venues", () => ({ deleteVenue: deleteVenueMock }));
vi.mock("../../utils/notify", () => ({ notifyError: notifyErrorMock }));
vi.mock("../../utils/lastOrdersApi", () => ({ requestLastOrders: requestLastOrdersMock }));

import ManageVenues from "./ManageVenues";

describe("ManageVenues stale deletion recovery", () => {
    beforeEach(() => {
        venuesStateMock.mockReturnValue({
            venues: {
                "venue-1": {
                    name: "Old name",
                    venueType: "pub",
                    address: "Old Road",
                    deleteToken: "old-delete-token",
                },
            },
            isLoading: false,
            isStale: false,
            errorMessage: null,
            retry: vi.fn(),
        });
        roleMock.mockReturnValue(true);
        deleteVenueMock.mockReset();
        notifyErrorMock.mockReset();
        requestLastOrdersMock.mockResolvedValue({
            locations: [
                { id: "location-a", name: "Cambridge" },
                { id: "location-b", name: "London" },
            ]
        });
    });

    it("defaults to All locations and combines the Location and Venue type filters", async () => {
        venuesStateMock.mockReturnValue({
            venues: {
                "venue-a": { name: "Anchor", venueType: "pub", locationId: "location-a" },
                "venue-b": { name: "Lion", venueType: "pub", locationId: "location-b" },
                "venue-c": { name: "Gallery", venueType: "restaurant", locationId: "location-a" },
            },
            isLoading: false,
            isStale: false,
            errorMessage: null,
            retry: vi.fn(),
        });

        render(<ManageVenues />);

        expect(await screen.findByText("Cambridge")).toBeTruthy();
        expect(screen.getByText("Cambridge")).toBeTruthy();
        expect(screen.getByText("London")).toBeTruthy();

        fireEvent.change(screen.getByLabelText("Filter by venue type:"), { target: { value: "restaurant" } });
        expect(screen.queryByText("Anchor")).toBeNull();
        expect(screen.getByText("Gallery")).toBeTruthy();

        fireEvent.click(screen.getByRole("tab", { name: "Edit locations" }));
        expect(screen.getByRole("button", { name: "Create" })).toBeTruthy();
    });

    it("offers a newly created Location in the venue filter without a refresh", async () => {
        let locations = [{ id: "location-a", name: "Cambridge" }];
        const createdLocation = { id: "location-c", name: "Manchester" };
        requestLastOrdersMock.mockImplementation(async (_path, options) => {
            if (options.method === "POST") {
                locations = [...locations, createdLocation];
                return createdLocation;
            }
            return { locations };
        });

        render(<ManageVenues />);
        await screen.findByRole("heading", { name: "Cambridge" });

        fireEvent.click(screen.getByRole("tab", { name: "Edit locations" }));
        await screen.findByRole("cell", { name: "Cambridge" });
        fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Manchester" } });
        fireEvent.click(screen.getByRole("button", { name: "Create", exact: true }));
        await screen.findByRole("cell", { name: "Manchester" });

        fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
        fireEvent.click(screen.getByRole("button", { name: "Filter by location:" }));
        fireEvent.change(screen.getByRole("textbox", { name: "Search locations" }), { target: { value: "manchester" } });

        expect(await screen.findByRole("button", { name: "Manchester", exact: true })).toBeInTheDocument();
    });

    it("shows the authoritative venue and requires a deliberate retry with its fresh token", async () => {
        deleteVenueMock
            .mockRejectedValueOnce(Object.assign(new Error("Venue changed"), {
                code: "precondition_failed",
                currentVenue: {
                    id: "venue-1",
                    name: "Current name",
                    venueType: "restaurant",
                    address: "Current Road",
                    notes: "Current notes",
                    deleteToken: "current-delete-token",
                },
            }))
            .mockResolvedValueOnce(undefined);

        render(<ManageVenues />);
        fireEvent.click(screen.getByRole("button", { name: "Delete", exact: true }));

        expect(await screen.findByRole("alert")).toHaveTextContent("Current name");
        expect(screen.getByRole("alert")).toHaveTextContent("restaurant");
        expect(screen.getByRole("alert")).toHaveTextContent("Current Road");
        expect(screen.getByRole("alert")).toHaveTextContent("Current notes");
        expect(deleteVenueMock).toHaveBeenCalledTimes(1);
        expect(deleteVenueMock).toHaveBeenCalledWith("venue-1", "old-delete-token");

        fireEvent.click(screen.getByRole("button", { name: "Delete reviewed venue", exact: true }));
        expect(deleteVenueMock).toHaveBeenCalledTimes(2);
        expect(deleteVenueMock).toHaveBeenLastCalledWith("venue-1", "current-delete-token");
        expect(notifyErrorMock).not.toHaveBeenCalled();
    });
});
