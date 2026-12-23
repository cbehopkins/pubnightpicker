// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ActivePoll from "./ActivePoll";
import { addVenueToMeet } from "../../dbtools/polls";
import { requestLastOrders } from "../../utils/lastOrdersApi";

const { useRoleMock, useOnlineStatusMock, autopopulateActionMock, pollVotePropsMock } = vi.hoisted(() => ({
    useRoleMock: vi.fn(),
    useOnlineStatusMock: vi.fn(),
    autopopulateActionMock: vi.fn(async () => undefined),
    pollVotePropsMock: vi.fn(),
}));

let discoveryVenues = {};
let defaultLocationID = null;

vi.mock("../../utils/lastOrdersApi", () => ({
    requestLastOrders: vi.fn(async (path, { query } = {}) => {
        if (path === "api/locations") {
            return { locations: [{ id: "location-a", name: "Cambridge" }, { id: "location-b", name: "London" }] };
        }
        if (path === "api/groups/group-a/default-location") {
            return { location_id: defaultLocationID };
        }
        return {
            venues: Object.entries(discoveryVenues)
                .filter(([id]) => query.location_id === undefined || (
                    id === "v1" ? query.location_id === "location-a" : id === "v2" ? query.location_id === "location-b" : true
                ))
                .map(([id, venue]) => ({ id, ...venue })),
            next_cursor: null,
        };
    }),
}));

vi.mock("../../dbtools/polls", () => ({
    addVenueToMeet: vi.fn(async () => undefined),
    deleteMeet: vi.fn(async () => undefined),
}));

vi.mock("react-redux", () => ({
    useSelector: (selector) => selector({ group: { groupId: "group-a" } }),
}));

vi.mock("../../hooks/useRole", () => ({
    default: useRoleMock,
}));

vi.mock("../../hooks/useOnlineStatus", () => ({
    default: useOnlineStatusMock,
}));

vi.mock("../../hooks/useAutopopulateAction", () => ({
    default: () => ({
        handleAutopopulate: autopopulateActionMock,
        isLoading: false,
    }),
}));

vi.mock("./PollVote", () => ({
    default: (props) => {
        pollVotePropsMock(props);
        return <div data-testid="poll-vote" />;
    },
}));

vi.mock("./VenueOptions", () => ({
    default: ({ venues, selectVenueHandler }) => (
        <select data-testid="venue-options-select" defaultValue="" onChange={selectVenueHandler}>
            <option value="">Select a venue to add here</option>
            {Object.keys(venues).map((id) => (
                <option key={id} value={id}>
                    {venues[id]?.name || id}
                </option>
            ))}
        </select>
    ),
}));

vi.mock("../pages/MeetChatModal", () => ({
    default: () => <div data-testid="event-chat-modal" />,
}));

function renderComponent(overrides = {}) {
    discoveryVenues = {
        v1: { name: "Venue 1", venueType: "pub", banned: true },
        v2: { name: "Venue 2", venueType: "pub" },
        v3: { name: "Venue 3", venueType: "pub" },
        v4: { name: "Venue 4", venueType: "pub" },
        ...(overrides.venueParameters || {}),
    };
    const result = render(
        <ActivePoll
            poll_id="poll-1"
            venues={discoveryVenues}
            poll_data={{ date: "2026-05-11", venues: { ...overrides.currentVenues } }}
            on_complete={vi.fn()}
        />
    );
    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    return result;
}

describe("ActivePoll autopopulate", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        defaultLocationID = null;

        useRoleMock.mockImplementation((role) => {
            if (role === "canAddPubToPoll") return true;
            return false;
        });

        useOnlineStatusMock.mockReturnValue({ isOnline: true });

    });

    afterEach(() => {
        cleanup();
    });

    it("renders autopopulate button when add-pub permission is available", () => {
        renderComponent();
        expect(screen.getByRole("button", { name: /autopopulate/i })).toBeTruthy();
    });

    it("does not show a notification-tool warning when an open Meet is rendered", () => {
        renderComponent();
        expect(screen.queryByText(/Notification Tool:/)).toBeNull();
    });

    it("passes the Meet to the on-demand action hook", () => {
        const venues = { v1: { name: "Venue 1" } };
        renderComponent({ currentVenues: venues });

        expect(pollVotePropsMock).toHaveBeenLastCalledWith(expect.objectContaining({
            poll_id: "poll-1",
            poll_data: { date: "2026-05-11", venues },
        }));
        expect(screen.getByRole("button", { name: /autopopulate/i }).hasAttribute("disabled")).toBe(false);
    });

    it("adds up to three distinct venues when autopopulate is clicked", async () => {
        renderComponent();

        fireEvent.click(screen.getByRole("button", { name: /autopopulate/i }));

        await waitFor(() => {
            expect(autopopulateActionMock).toHaveBeenCalledTimes(1);
        });
    });

    it("keeps the action available when the previous result was empty", () => {
        renderComponent();
        expect(screen.getByRole("button", { name: /autopopulate/i }).hasAttribute("disabled")).toBe(false);
    });

    it("adds banned venue manually and shows warning", async () => {
        renderComponent();

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        await screen.findByRole("option", { name: "Venue 1" });
        fireEvent.change(screen.getByTestId("venue-options-select"), { target: { value: "v1" } });
        fireEvent.click(within(screen.getByRole("dialog", { name: "Add a venue" })).getByRole("button", { name: "Add venue" }));

        await waitFor(() => {
            expect(addVenueToMeet).toHaveBeenCalledWith("v1", "poll-1");
        });

        expect(screen.getByRole("alert").textContent).toMatch(/marked as banned/i);
    });

    it("filters domain Venue attributes without excluding other Venue types", async () => {
        renderComponent({
            venueParameters: {
                v1: { name: "Garden restaurant", venueType: "restaurant", dogFriendly: true, beerGarden: true, outOfTown: false },
                v2: { name: "Out of town event", venueType: "event", dogFriendly: true, beerGarden: true, outOfTown: true },
                v3: { name: "Indoor pub", venueType: "pub", dogFriendly: true, beerGarden: false },
                v4: { name: "No dogs pub", venueType: "pub", dogFriendly: false, beerGarden: true },
            }
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        fireEvent.click(screen.getByRole("checkbox", { name: "Dog Friendly" }));
        fireEvent.click(screen.getByRole("checkbox", { name: "Beer Garden" }));
        fireEvent.click(screen.getAllByRole("checkbox", { name: "Out Of Town (Cambridge)" })[1]);

        expect(await screen.findByRole("option", { name: "Garden restaurant" })).toBeTruthy();
        expect(screen.queryByRole("option", { name: "Out of town event" })).toBeNull();
        expect(screen.queryByRole("option", { name: "Indoor pub" })).toBeNull();
        expect(screen.queryByRole("option", { name: "No dogs pub" })).toBeNull();
    });

    it("selects the active Group default and falls back to All", async () => {
        defaultLocationID = "location-a";
        renderComponent({
            venueParameters: {
                v1: { name: "Cambridge Pub", venueType: "pub" },
                v2: { name: "London Pub", venueType: "pub" },
            },
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        const locationSelect = await screen.findByLabelText("Filter by location:");
        await waitFor(() => expect(locationSelect).toHaveValue("location-a"));
        expect(await screen.findByRole("option", { name: "Cambridge Pub" })).toBeTruthy();
        expect(screen.queryByRole("option", { name: "London Pub" })).toBeNull();

        defaultLocationID = null;
        fireEvent.change(locationSelect, { target: { value: "all" } });
        expect(locationSelect).toHaveValue("all");
    });

    it("filters Poll Venues by the selected Location and preserves All", async () => {
        renderComponent({
            venueParameters: {
                v1: { name: "Cambridge Pub", venueType: "pub" },
                v2: { name: "London Pub", venueType: "pub" },
            },
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        const locationSelect = await screen.findByLabelText("Filter by location:");
        expect(locationSelect).toHaveValue("all");
        expect(await screen.findByRole("option", { name: "Cambridge Pub" })).toBeTruthy();
        expect(screen.getByRole("option", { name: "London Pub" })).toBeTruthy();

        fireEvent.change(locationSelect, { target: { value: "location-a" } });
        expect(await screen.findByRole("option", { name: "Cambridge Pub" })).toBeTruthy();
        expect(screen.queryByRole("option", { name: "London Pub" })).toBeNull();

        fireEvent.change(locationSelect, { target: { value: "all" } });
        expect(await screen.findByRole("option", { name: "London Pub" })).toBeTruthy();
    });

    it("uses the exclusion label to filter out of town venues", async () => {
        renderComponent({
            venueParameters: {
                v1: { name: "In town", outOfTown: false },
                v2: { name: "Out of town", outOfTown: true },
            }
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        fireEvent.click(screen.getAllByText("Out Of Town (Cambridge)")[1]);

        expect(await screen.findByRole("option", { name: "In town" })).toBeTruthy();
        expect(screen.queryByRole("option", { name: "Out of town" })).toBeNull();
    });

    it.each([
        ["Food", "food"],
        ["Parking", "parking"],
        ["Out Of Town (Cambridge)", "outOfTown"],
        ["Banned", "banned"],
    ])("filters available venues by %s", async (label, field) => {
        renderComponent({
            venueParameters: {
                v1: { name: "Matching venue", [field]: true },
                v2: { name: "Other venue", [field]: false },
            },
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        await screen.findByRole("option", { name: "Other venue" });
        const venueRequests = requestLastOrders.mock.calls.filter(([path]) => path === "api/venues").length;
        fireEvent.click(screen.getAllByRole("checkbox", { name: label })[0]);

        await waitFor(() => expect(screen.queryByRole("option", { name: "Other venue" })).toBeNull());
        expect(await screen.findByRole("option", { name: "Matching venue" })).toBeTruthy();
        expect(requestLastOrders.mock.calls.filter(([path]) => path === "api/venues")).toHaveLength(venueRequests);
    });

    it("filters domain venues and excludes choices already on the meet", async () => {
        renderComponent({
            currentVenues: { v1: { name: "Venue 1" } },
            venueParameters: {
                v1: { name: "Venue 1", dogFriendly: true },
                v2: { name: "Venue 2", dogFriendly: true },
            },
        });

        fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
        fireEvent.click(screen.getByRole("checkbox", { name: "Dog Friendly" }));
        expect(await screen.findByRole("option", { name: "Venue 2" })).toBeTruthy();
        expect(screen.queryByRole("option", { name: "Venue 1" })).toBeNull();
        expect(screen.queryByRole("option", { name: "Venue 3" })).toBeNull();
    });
});
