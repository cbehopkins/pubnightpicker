// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { requestMock } = vi.hoisted(() => ({ requestMock: vi.fn() }));

vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {},
    requestLastOrders: requestMock,
}));

import GroupProperties from "./GroupProperties";

describe("Group properties", () => {
    beforeEach(() => requestMock.mockReset());

    it("loads and saves the Meet Complete Template", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return { meet_complete_template: "Existing template" };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return { meet_complete_template: options.body.meet_complete_template };
            }
            if (path === "api/locations" && options.method === "GET") {
                return { locations: [] };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        const template = await screen.findByLabelText("Meet Complete Template");
        await waitFor(() => expect(template).toHaveValue("Existing template"));

        fireEvent.change(template, { target: { value: "Updated template" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({ method: "PATCH", body: { meet_complete_template: "Updated template" } }),
        ));
        expect(template).toHaveValue("Updated template");
    });

    it("loads and clears the default Location without changing the template", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return { meet_complete_template: "Existing template", default_location_id: "location-a" };
            }
            if (path === "api/locations" && options.method === "GET") {
                return { locations: [{ id: "location-a", name: "Cambridge" }, { id: "location-b", name: "London" }] };
            }
            if (path === "api/locations/location-a" && options.method === "GET") {
                return { id: "location-a", name: "Cambridge" };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return { meet_complete_template: "Existing template", ...options.body };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        const location = await screen.findByLabelText("Default Location");
        await waitFor(() => expect(location).toHaveValue("location-a"));
        fireEvent.change(location, { target: { value: "" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({ method: "PATCH", body: { default_location_id: null } }),
       ));
    });
});
