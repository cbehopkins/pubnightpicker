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

    it("loads and saves a weekly auto-completion schedule", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return {
                    meet_complete_template: "Existing template",
                    default_location_id: "location-a",
                    automatic_meet_completion_schedule: {
                        frequency: "weekly",
                        interval: 1,
                        weekdays: [1, 3],
                        time: "16:00",
                        timezone: "Europe/London",
                    },
                };
            }
            if (path === "api/locations" && options.method === "GET") {
                return { locations: [{ id: "location-a", name: "Cambridge" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return {
                    meet_complete_template: "Existing template",
                    default_location_id: "location-a",
                    ...options.body,
                };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        const scheduleEnabled = await screen.findByRole("checkbox", { name: "Enable Autocomplete Schedule" });
        await waitFor(() => expect(scheduleEnabled).toBeChecked());
        expect(screen.getByLabelText("Repeat every")).toHaveValue(1);
        expect(screen.getByLabelText("Frequency")).toHaveValue("weekly");
        expect(screen.getByLabelText("Time")).toHaveValue("16:00");
        expect(screen.getByLabelText("Timezone")).toHaveValue("Europe/London");

        fireEvent.change(screen.getByLabelText("Time"), { target: { value: "17:30" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({
                method: "PATCH",
                body: {
                    automatic_meet_completion_schedule: {
                        frequency: "weekly",
                        interval: 1,
                        weekdays: [1, 3],
                        time: "17:30",
                        timezone: "Europe/London",
                    },
                },
            }),
       ));
    });

    it("removes an existing schedule with JSON null", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return {
                    meet_complete_template: "Existing template",
                    default_location_id: "location-a",
                    automatic_meet_completion_schedule: {
                        frequency: "daily",
                        interval: 1,
                        time: "16:00",
                        timezone: "Europe/London",
                    },
                };
            }
            if (path === "api/locations" && options.method === "GET") {
                return { locations: [{ id: "location-a", name: "Cambridge" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return {
                    meet_complete_template: "Existing template",
                    default_location_id: "location-a",
                    automatic_meet_completion_schedule: null,
                };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        const scheduleEnabled = await screen.findByRole("checkbox", { name: "Enable Autocomplete Schedule" });
        await waitFor(() => expect(scheduleEnabled).toBeChecked());
        fireEvent.click(scheduleEnabled);
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({
                method: "PATCH",
                body: { automatic_meet_completion_schedule: null },
            }),
        ));
    });

    it("creates a monthly ordinal-weekday schedule", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return { meet_complete_template: "Existing template", automatic_meet_completion_schedule: null };
            }
            if (path === "api/locations" && options.method === "GET") {
                return { locations: [] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return { meet_complete_template: "Existing template", ...options.body };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        fireEvent.click(await screen.findByRole("checkbox", { name: "Enable Autocomplete Schedule" }));
        fireEvent.change(screen.getByLabelText("Frequency"), { target: { value: "monthly" } });
        fireEvent.click(screen.getByRole("radio", { name: "Specific weekday" }));
        fireEvent.change(screen.getByLabelText("Ordinal"), { target: { value: "-1" } });
        fireEvent.change(screen.getByLabelText("Month weekday"), { target: { value: "4" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({
                method: "PATCH",
                body: {
                    automatic_meet_completion_schedule: {
                        frequency: "monthly",
                        interval: 1,
                        time: "16:00",
                        timezone: "Europe/London",
                        weekday: 4,
                        nth: -1,
                    },
                },
            }),
        ));
    });

    it("loads and edits a yearly fixed-date schedule", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return {
                    meet_complete_template: "Existing template",
                    automatic_meet_completion_schedule: {
                        frequency: "yearly",
                        interval: 1,
                        month: 6,
                        month_day: 12,
                        time: "16:00",
                        timezone: "Europe/London",
                    },
                };
            }
            if (path === "api/locations" && options.method === "GET") return { locations: [] };
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return { meet_complete_template: "Existing template", ...options.body };
            }
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        await waitFor(() => expect(screen.getByLabelText("Frequency")).toHaveValue("yearly"));
        fireEvent.change(screen.getByLabelText("Month"), { target: { value: "11" } });
        fireEvent.change(screen.getByLabelText("Day of Month"), { target: { value: "30" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        await waitFor(() => expect(requestMock).toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({
                method: "PATCH",
                body: {
                    automatic_meet_completion_schedule: {
                        frequency: "yearly",
                        interval: 1,
                        month: 11,
                        month_day: 30,
                        time: "16:00",
                        timezone: "Europe/London",
                    },
                },
            }),
        ));
    });

    it("shows validation feedback without saving when an ordinal rule is invalid", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return {
                    meet_complete_template: "Existing template",
                    automatic_meet_completion_schedule: {
                        frequency: "monthly",
                        interval: 1,
                        weekday: 4,
                        nth: 0,
                        time: "16:00",
                        timezone: "Europe/London",
                    },
                };
            }
            if (path === "api/locations" && options.method === "GET") return { locations: [] };
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        await waitFor(() => expect(screen.getByLabelText("Frequency")).toHaveValue("monthly"));
        fireEvent.change(screen.getByLabelText("Time"), { target: { value: "17:30" } });
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        expect(await screen.findByText("Ordinal must be 1, 2, 3, 4, 5, or -1.")).toBeInTheDocument();
        expect(requestMock).not.toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({ method: "PATCH" }),
        );
    });

    it("shows validation feedback without saving when no weekdays are selected", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path == null) return {};
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return { meet_complete_template: "Existing template", automatic_meet_completion_schedule: null };
            }
            if (path === "api/locations" && options.method === "GET") return { locations: [] };
            throw new Error(`Unexpected request: ${path}`);
        });

        render(<GroupProperties />);

        fireEvent.click(await screen.findByRole("checkbox", { name: "Enable Autocomplete Schedule" }));
        fireEvent.change(screen.getByLabelText("Frequency"), { target: { value: "weekly" } });
        fireEvent.click(screen.getByLabelText("Monday"));
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

        expect(await screen.findByText("Choose at least one weekday.")).toBeInTheDocument();
        expect(requestMock).not.toHaveBeenCalledWith(
            "api/groups/group-a/settings",
            expect.objectContaining({ method: "PATCH" }),
        );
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
