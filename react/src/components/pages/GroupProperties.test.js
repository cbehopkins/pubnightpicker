// @vitest-environment jsdom

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

const { requestMock } = vi.hoisted(() => ({ requestMock: vi.fn() }));

vi.mock("../../utils/lastOrdersApi", () => ({
    LastOrdersApiError: class LastOrdersApiError extends Error {},
    requestLastOrders: requestMock,
}));

import GroupProperties from "./GroupProperties";

describe("Group properties", () => {
    it("loads and saves the Meet Complete Template", async () => {
        requestMock.mockImplementation(async (path, options = {}) => {
            if (path === "api/groups" && options.method === "GET") {
                return { groups: [{ id: "group-a", name: "ampubnight", visibility: "public" }] };
            }
            if (path === "api/groups/group-a/settings" && options.method === "GET") {
                return { meet_complete_template: "Existing template" };
            }
            if (path === "api/groups/group-a/settings" && options.method === "PATCH") {
                return { meet_complete_template: options.body.meet_complete_template };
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
});
