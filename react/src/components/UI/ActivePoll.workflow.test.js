// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Provider } from "react-redux";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ActivePoll from "./ActivePoll";
import ActivePolls from "../pages/ActivePolls";
import { store } from "../../store";
import { authAdded, clearAuth, setRoles, setRolesStatus } from "../../store/authSlice";
import { setGroupId } from "../../store/groupSlice";

const { requestMock, streamMock } = vi.hoisted(() => ({
  requestMock: vi.fn(),
  streamMock: vi.fn(),
}));
let attendanceStreamOptions;

vi.mock("../../utils/lastOrdersApi", () => ({
  LastOrdersApiError: class LastOrdersApiError extends Error { },
  requestLastOrders: requestMock,
  streamLastOrders: streamMock,
}));

vi.mock("./NewPoll", () => ({ default: () => null }));
vi.mock("../pages/CompletePollModal", () => ({ default: () => null }));

describe("Active Poll workflow", () => {
  beforeEach(() => {
    attendanceStreamOptions = null;
    store.dispatch(authAdded({ uid: "member-1" }));
    store.dispatch(setRoles({ canVote: true, canAddPubToPoll: true }));
    store.dispatch(setRolesStatus({ status: "ready" }));
    store.dispatch(setGroupId("group-1"));
    requestMock.mockImplementation(async (path, options) => {
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      if (path === "api/venues") return { venues: options.query.food === "true" ? [] : [{ id: "anchor", name: "The Anchor" }, { id: "mill", name: "The Mill", food: false }], next_cursor: null };
      return {};
    });
    streamMock.mockImplementation((path, options) => {
      if (path.endsWith("/attendance/stream")) attendanceStreamOptions = options;
      return new Promise((resolve) => options.signal.addEventListener("abort", resolve, { once: true }));
    });
  });

  afterEach(() => {
    cleanup();
    store.dispatch(clearAuth());
    store.dispatch(setGroupId(null));
    vi.clearAllMocks();
  });

  it("shows a streamed Event candidate using its current Venue name", async () => {
    let openStreamOptions;
    streamMock.mockImplementation((path, options) => {
      if (path === "api/meets/group-1/open/stream") openStreamOptions = options;
      return new Promise((resolve) => options.signal.addEventListener("abort", resolve, { once: true }));
    });
    requestMock.mockImplementation(async (path) => {
      if (path === "api/venues/event-1") return { id: "event-1", name: "Journey Event", venue_type: "event" };
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });

    render(<Provider store={store}><ActivePolls /></Provider>);
    await waitFor(() => expect(openStreamOptions).toBeDefined());
    act(() => openStreamOptions.onmessage({
      event: "open_meets",
      data: JSON.stringify({
        cursor: "cursor-1",
        meets: [{ id: "meet-1", date: "2099-12-17", voting_complete: false, venue: null, candidate_venue_ids: ["event-1"], previous_venue_ids: [], restaurant_id: null, restaurant_time: null }],
      }),
    }));

    expect(await screen.findByRole("row", { name: /Journey Event/ })).toBeTruthy();
  });

  it("keeps venue management in the editor's Edit venues tab", () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" }, mill: { name: "The Mill" } }} on_complete={vi.fn()} /></Provider>);

    const tabs = screen.getByRole("tablist");
    expect(within(tabs).getByRole("tab", { name: "Vote", selected: true })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /autopopulate/i })).toBeNull();

    fireEvent.click(within(tabs).getByRole("tab", { name: "Edit venues" }));
    expect(screen.getByRole("button", { name: /autopopulate/i })).toBeTruthy();
    expect(screen.getByRole("button", { name: /add venue/i })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /vote for/i })).toBeNull();
  });

  it("returns from Edit venues to Vote mode", () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    expect(screen.queryByRole("columnheader", { name: "Attendance" })).toBeNull();
    fireEvent.click(screen.getByRole("tab", { name: "Vote" }));

    expect(screen.getByRole("columnheader", { name: "Attendance" })).toBeTruthy();
  });

  it("keeps Vote mode selected when an attendance stream snapshot rerenders the ballot", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    const tabs = screen.getByRole("tablist", { name: "Poll modes for 2026-12-18" });
    await waitFor(() => expect(attendanceStreamOptions?.signal.aborted).toBe(false));
    fireEvent.click(within(tabs).getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(within(tabs).getByRole("tab", { name: "Vote" }));
    await waitFor(() => expect(attendanceStreamOptions?.signal.aborted).toBe(false));

    act(() => attendanceStreamOptions.onmessage({
      event: "attendance_snapshots",
      data: JSON.stringify({
        cursor: "group-cursor-1",
        meets: [{
          meet_id: "meet-1",
          cursor: "meet-cursor-1",
          entries: { any: { can_come: ["member-1"], cannot_come: [], eta: {} } },
          participants: { "member-1": { id: "member-1", name: "Member One" } },
        }],
      }),
    }));

    expect(within(tabs).getByRole("tab", { name: "Vote", selected: true })).toBeTruthy();
    const anyVenueRow = screen.getByText("Any venue").closest("tr");
    expect(within(anyVenueRow).getByRole("button", { name: "Going", pressed: true })).toBeTruthy();
  });

  it("adds a venue selected in the edit dialog", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" }, mill: { name: "The Mill" } }} on_complete={vi.fn()} /></Provider>);

    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    const dialog = screen.getByRole("dialog", { name: "Add a venue" });
    expect(within(dialog).getByRole("combobox", { name: "Filter by venue type:" })).toBeTruthy();
    expect(within(dialog).getByRole("combobox", { name: "Venue" })).toBeTruthy();
    await within(dialog).findByRole("option", { name: "The Mill" });
    expect(within(dialog).queryByRole("option", { name: "The Anchor" })).toBeNull();
    fireEvent.change(within(dialog).getByLabelText("Venue"), { target: { value: "mill" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add venue" }));

    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/meet/meet-1/candidates/mill", { method: "PUT" }));
  });

  it("loads all matching venue pages without a load more button", async () => {
    requestMock.mockImplementation(async (path, options) => {
      if (path === "api/venues") {
        return options.query.cursor
          ? { venues: [{ id: "mill", name: "The Mill" }], next_cursor: null }
          : { venues: [{ id: "anchor", name: "The Anchor" }, { id: "bell", name: "The Bell" }], next_cursor: "next-page" };
      }
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    const dialog = screen.getByRole("dialog", { name: "Add a venue" });
    expect(await within(dialog).findByRole("option", { name: "The Mill" })).toBeTruthy();
    expect(within(dialog).getByRole("option", { name: "The Bell" })).toBeTruthy();
    expect(within(dialog).queryByRole("option", { name: "The Anchor" })).toBeNull();
    expect(within(dialog).queryByRole("button", { name: /load more/i })).toBeNull();
    expect(requestMock).toHaveBeenCalledWith("api/venues", expect.objectContaining({ query: { limit: "20", cursor: "next-page" } }));
  });

  it("warns when a discovered banned Venue is added", async () => {
    requestMock.mockImplementation(async (path) => {
      if (path === "api/venues") return { venues: [{ id: "mill", name: "The Mill", banned: true }], next_cursor: null };
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: {} }} venues={{}} on_complete={vi.fn()} /></Provider>);

    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    const dialog = screen.getByRole("dialog", { name: "Add a venue" });
    await within(dialog).findByRole("option", { name: "The Mill" });
    fireEvent.change(within(dialog).getByLabelText("Venue"), { target: { value: "mill" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add venue" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("The Mill is marked as banned");
  });

  it("clears the selection when the add-venue dialog is cancelled", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" }, mill: { name: "The Mill" } }} on_complete={vi.fn()} /></Provider>);
    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    let dialog = screen.getByRole("dialog", { name: "Add a venue" });
    await within(dialog).findByRole("option", { name: "The Mill" });
    fireEvent.change(within(dialog).getByLabelText("Venue"), { target: { value: "mill" } });
    expect(within(dialog).getByRole("button", { name: "Add venue" }).disabled).toBe(false);
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Add a venue" })).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    dialog = screen.getByRole("dialog", { name: "Add a venue" });
    await within(dialog).findByRole("option", { name: "The Mill" });
    expect(within(dialog).getByRole("button", { name: "Add venue" }).disabled).toBe(true);
  });

  it("does not add a previously selected venue that the filters now exclude", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" }, mill: { name: "The Mill", food: false } }} on_complete={vi.fn()} /></Provider>);
    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Add venue" }));
    const dialog = screen.getByRole("dialog", { name: "Add a venue" });
    await within(dialog).findByRole("option", { name: "The Mill" });
    fireEvent.change(within(dialog).getByLabelText("Venue"), { target: { value: "mill" } });
    expect(within(dialog).getByRole("button", { name: "Add venue" }).disabled).toBe(false);
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "Food" }));
    await waitFor(() => expect(within(dialog).queryByRole("option", { name: "The Mill" })).toBeNull());
    expect(within(dialog).getByRole("button", { name: "Add venue" }).disabled).toBe(true);
  });

  it("shows individual ticks as selected but disables them while Any venue is selected", async () => {
    requestMock.mockImplementation(async (path) => {
      if (path.endsWith("/votes")) return { options: [{ id: "any", total: 1, anonymous_count: 1, voters: [] }], selected_option_ids: ["any"] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    const venueVote = await screen.findByRole("button", { name: "Vote for The Anchor" });
    expect(venueVote.getAttribute("aria-pressed")).toBe("true");
    expect(venueVote.hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Vote for any venue" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("disables a pending individual vote retry while Any venue is selected", async () => {
    requestMock.mockImplementation(async (path) => {
      if (path.endsWith("/votes/anchor")) throw new Error("Vote unavailable");
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/meet/meet-1/votes", expect.objectContaining({ method: "GET" })));
    fireEvent.click(screen.getByRole("button", { name: "Vote for The Anchor" }));
    const retry = await screen.findByRole("button", { name: "Retry vote" });
    fireEvent.click(screen.getByRole("button", { name: "Vote for any venue" }));
    await waitFor(() => expect(retry.disabled).toBe(true));
  });

  it("sets Any-Venue attendance through the standing-response API", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    const attendance = screen.getByLabelText("Attendance for the Meet");
    fireEvent.click(within(attendance).getByRole("button", { name: "Going" }));

    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("/api/meet/meet-1/attendance/any", expect.objectContaining({ method: "PUT", body: { status: "attending" } })));
    expect(within(attendance).queryByRole("button", { name: /ETA/i })).toBeNull();
  });

  it("sets a venue ETA using the saved default as the starting time", async () => {
    requestMock.mockImplementation(async (path) => {
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: { anchor: { can_come: ["member-1"], cannot_come: [], eta: {} } }, participants: { "member-1": { id: "member-1" } } };
      if (path.endsWith("/private-profile")) return { defaultArrivalTime: "20:00" };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);

    fireEvent.click(await screen.findByRole("button", { name: "Add ETA for The Anchor" }));
    expect(screen.getByLabelText("Arrival time").value).toBe("20:00");
    fireEvent.change(screen.getByLabelText("Arrival time"), { target: { value: "20:30" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("/api/meet/meet-1/attendance/anchor", expect.objectContaining({ method: "PATCH", body: { eta: "20:30" } })));
  });

  it("keeps inherited Any-Venue attendance off restaurants and prevents withdrawing it on an individual row", async () => {
    requestMock.mockImplementation(async (path) => {
      if (path.endsWith("/votes")) return { options: [], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: { any: { can_come: [], cannot_come: ["member-1"], eta: {} } }, participants: { "member-1": { id: "member-1" } } };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true, bistro: true } }} venues={{ anchor: { name: "The Anchor", venueType: "pub" }, bistro: { name: "The Bistro", venueType: "restaurant" } }} on_complete={vi.fn()} /></Provider>);

    await waitFor(() => expect(within(screen.getByLabelText("Attendance for The Anchor")).getByRole("button", { name: "Can't go" }).getAttribute("aria-pressed")).toBe("true"));
    expect(within(screen.getByLabelText("Attendance for The Anchor")).getByRole("button", { name: "Can't go" }).disabled).toBe(true);
    expect(within(screen.getByLabelText("Attendance for The Bistro")).getByRole("button", { name: "Can't go" }).getAttribute("aria-pressed")).toBe("false");
  });

  it("does not show mode tabs to a voter without edit or completion permissions", () => {
    store.dispatch(setRoles({ canVote: true }));
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(screen.getByRole("button", { name: "Vote for The Anchor" })).toBeTruthy();
  });

  it("shows venues but hides vote totals from signed-out visitors", () => {
    store.dispatch(clearAuth());
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    expect(screen.getByText("The Anchor")).toBeTruthy();
    expect(screen.queryByRole("columnheader", { name: "Votes" })).toBeNull();
    expect(screen.queryByText(/\d+ votes?/)).toBeNull();
    expect(screen.queryByRole("button", { name: /vote for/i })).toBeNull();
  });

  it("shows totals but not voter names to a signed-in user without those permissions", async () => {
    store.dispatch(setRoles({}));
    requestMock.mockImplementation(async (path) => {
      if (path.endsWith("/votes")) return { options: [{ id: "anchor", total: 2, anonymous_count: 0, voters: [{ id: "other", name: "Alex" }] }], selected_option_ids: [] };
      if (path.endsWith("/attendance")) return { meet_id: "meet-1", cursor: "cursor", entries: {}, participants: {} };
      return {};
    });
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    const row = screen.getByText("The Anchor").closest("tr");
    await waitFor(() => expect(row.textContent).toContain("2 votes"));
    expect(row.textContent).not.toContain("Alex");
    expect(within(row).queryByRole("button", { name: /vote for/i })).toBeNull();
    expect(within(row).queryByRole("button", { name: /show voters/i })).toBeNull();
  });

  it("casts a venue vote through Last Orders", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/meet/meet-1/votes", expect.objectContaining({ method: "GET" })));
    fireEvent.click(screen.getByRole("button", { name: "Vote for The Anchor" }));
    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/meet/meet-1/votes/anchor", { method: "PUT" }));
  });

  it("removes a candidate through Last Orders in edit mode", async () => {
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={vi.fn()} /></Provider>);
    fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
    fireEvent.click(screen.getByRole("button", { name: "Remove The Anchor" }));
    await waitFor(() => expect(requestMock).toHaveBeenCalledWith("api/meet/meet-1/candidates/anchor", { method: "DELETE" }));
  });

  it("opens the existing completion workflow without voting or attendance controls", () => {
    store.dispatch(setRoles({ admin: true }));
    const onComplete = vi.fn();
    render(<Provider store={store}><ActivePoll poll_id="meet-1" poll_data={{ date: "2026-12-18", venues: { anchor: true } }} venues={{ anchor: { name: "The Anchor" } }} on_complete={onComplete} /></Provider>);
    fireEvent.click(screen.getByRole("tab", { name: "Complete poll" }));
    expect(screen.queryByRole("button", { name: /vote for/i })).toBeNull();
    expect(screen.queryByRole("button", { name: "Going" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Choose The Anchor", exact: true }));
    expect(onComplete).toHaveBeenCalledWith("anchor", "The Anchor", "meet-1");
  });
});
