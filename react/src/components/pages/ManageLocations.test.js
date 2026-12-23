// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ManageLocations, { normalizeLocationName, validateLocationName } from "./ManageLocations";

const { requestMock } = vi.hoisted(() => ({ requestMock: vi.fn() }));

vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {},
    requestLastOrders: requestMock,
}));

vi.mock("../../permissions", () => ({
    getUserFacingErrorMessage: (_error, fallback) => fallback,
}));

describe("Location management", () => {
    beforeEach(() => {
        requestMock.mockReset();
        requestMock.mockResolvedValue({ locations: [] });
    });
    afterEach(cleanup);

    it("uses Unicode case folding for reserved and duplicate names", () => {
        expect(normalizeLocationName("  Straße  ")).toBe("strasse");
        expect(validateLocationName(" ALL ", [])).toBe('The name "all" is reserved.');
        expect(validateLocationName("Straße", [{ id: "one", name: "STRASSE" }], null)).toContain("already exists");
        expect(validateLocationName("Straße", [{ id: "one", name: "STRASSE" }], "one")).toBeNull();
    });

    it("loads and creates a Location", async () => {
        requestMock
            .mockResolvedValueOnce({ locations: [{ id: "existing", name: "Cambridge", map_url: null }] })
            .mockResolvedValueOnce({ id: "created", name: "London", map_url: "https://maps.example.test/london" });

        render(<ManageLocations />);
        await screen.findByText("Cambridge");

        fireEvent.change(screen.getByLabelText("Name"), { target: { value: "London" } });
        fireEvent.change(screen.getByLabelText(/Map URL/), { target: { value: "https://maps.example.test/london" } });
        fireEvent.click(screen.getByRole("button", { name: "Create" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/locations", expect.objectContaining({
            method: "POST",
            body: { name: "London", map_url: "https://maps.example.test/london" },
        })));
        expect(await screen.findByText("London")).toBeInTheDocument();
    });

    it("rejects reserved names before sending a create request", async () => {
        requestMock.mockResolvedValueOnce({ locations: [] });
        render(<ManageLocations />);
        await screen.findByText("No Locations.");

        fireEvent.change(screen.getByLabelText("Name"), { target: { value: "All" } });
        expect(screen.getByText('The name "all" is reserved.')).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
        expect(requestMock).toHaveBeenCalledTimes(1);
    });
});
