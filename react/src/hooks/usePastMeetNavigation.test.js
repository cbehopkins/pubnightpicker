// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { configureStore } from "@reduxjs/toolkit";
import { Provider, useDispatch, useSelector } from "react-redux";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import groupReducer, { setGroupId } from "../store/groupSlice";
import { usePastMeetNavigation } from "./usePastMeetNavigation";

const { requestLastOrdersMock } = vi.hoisted(() => ({
  requestLastOrdersMock: vi.fn(),
}));

vi.mock("../firebase", () => ({ db: {} }));
vi.mock("firebase/firestore", () => ({
  collection: vi.fn((...args) => args),
  query: vi.fn((...args) => args),
  where: vi.fn((...args) => args),
}));
vi.mock("./useQueryDb", () => ({ default: vi.fn() }));
vi.mock("../utils/lastOrdersApi", () => ({
  LastOrdersApiError: class LastOrdersApiError extends Error {},
  requestLastOrders: requestLastOrdersMock,
  streamLastOrders: vi.fn(),
}));

function createStore(groupId = "group-a") {
  return configureStore({
    reducer: { group: groupReducer },
    preloadedState: { group: { groupId } },
  });
}

function PastMeetNavigationHarness() {
  const dispatch = useDispatch();
  const navigate = useNavigate();
  const location = useLocation();
  const groupId = useSelector((state) => state.group.groupId);
  const navigation = usePastMeetNavigation(groupId);
  const meetIds = Object.keys(navigation.meetData.meets);

  return (
    <>
      <div>Page {navigation.pageNumber}</div>
      <div data-testid="location-search">{location.search}</div>
      <div data-testid="meet-ids">{meetIds.join(",")}</div>
      {navigation.isLoading && <div role="status">Loading</div>}
      {navigation.errorMessage && <div role="alert">{navigation.errorMessage}</div>}
      <button onClick={navigation.goToNewerPage} disabled={!navigation.hasPreviousPage || navigation.isLoading}>Newer</button>
      <button onClick={navigation.goToOlderPage} disabled={!navigation.hasNextPage || navigation.isLoading}>Older</button>
      <select aria-label="Page size" value={navigation.pageSize} onChange={(event) => navigation.setPageSize(Number(event.target.value))}>
        <option value={5}>5</option>
        <option value={10}>10</option>
        <option value={20}>20</option>
      </select>
      <button onClick={navigation.retry}>Retry</button>
      <button onClick={() => dispatch(setGroupId("group-b"))}>Change Group</button>
      <button onClick={() => navigate(-1)}>Back</button>
      <button onClick={() => navigate(1)}>Forward</button>
    </>
  );
}

function renderNavigation(initialEntry = "/past_meets", store = createStore()) {
  return render(
    <Provider store={store}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/past_meets" element={<PastMeetNavigationHarness />} />
        </Routes>
      </MemoryRouter>
    </Provider>
  );
}

function pastMeetResponse(groupId, cursor) {
  return {
    meets: [{ id: `${groupId}-${cursor || "first"}`, date: "2026-03-20", venue: null }],
    next_cursor: cursor === "cursor-3" ? null : cursor === "cursor-2" ? "cursor-3" : "cursor-2",
  };
}

beforeEach(() => {
  requestLastOrdersMock.mockReset();
  requestLastOrdersMock.mockImplementation((path, options) => {
    const groupId = decodeURIComponent(path.split("/")[2]);
    const cursor = options.query.before || null;
    return Promise.resolve(pastMeetResponse(groupId, cursor));
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("Past Meet navigation workflow", () => {
  it("restores URL state, navigates both ways, preserves other parameters, and resets supported page sizes", async () => {
    renderNavigation("/past_meets?pastPageSize=10&pastCursorTrail=restored&keep=one");

    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-a-restored"));
    expect(screen.getByText("Page 2")).toBeTruthy();
    expect(requestLastOrdersMock).toHaveBeenLastCalledWith("api/meets/group-a/past", expect.objectContaining({
      query: { limit: "10", before: "restored" },
    }));

    fireEvent.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(screen.getByText("Page 3")).toBeTruthy());
    expect(new URLSearchParams(screen.getByTestId("location-search").textContent)).toEqual(new URLSearchParams("?pastPageSize=10&pastCursorTrail=restored,cursor-2&keep=one"));

    fireEvent.click(screen.getByRole("button", { name: "Newer" }));
    await waitFor(() => expect(screen.getByText("Page 2")).toBeTruthy());
    fireEvent.change(screen.getByRole("combobox", { name: "Page size" }), { target: { value: "20" } });
    await waitFor(() => expect(screen.getByTestId("location-search").textContent).toContain("pastPageSize=20"));
    expect(screen.getByTestId("location-search").textContent).toContain("keep=one");
    expect(screen.getByTestId("location-search").textContent).not.toContain("pastCursorTrail");
    await waitFor(() => expect(requestLastOrdersMock).toHaveBeenLastCalledWith("api/meets/group-a/past", expect.objectContaining({
      query: { limit: "20" },
    })));
  });

  it("follows browser back and forward through the cursor trail", async () => {
    renderNavigation();

    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-a-first"));
    fireEvent.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(screen.getByText("Page 2")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(screen.getByText("Page 3")).toBeTruthy());
    expect(screen.getByRole("button", { name: "Older" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Newer" })).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    await waitFor(() => expect(screen.getByText("Page 2")).toBeTruthy());
    fireEvent.click(screen.getByRole("button", { name: "Forward" }));
    await waitFor(() => expect(screen.getByText("Page 3")).toBeTruthy());
  });

  it("clears the old Group cursor and hides old results while the new request is pending", async () => {
    let resolveGroupB;
    requestLastOrdersMock.mockImplementation((path, options) => {
      const groupId = decodeURIComponent(path.split("/")[2]);
      if (groupId === "group-b") {
        return new Promise((resolve) => { resolveGroupB = resolve; });
      }
      return Promise.resolve(pastMeetResponse(groupId, options.query.before || null));
    });
    const store = createStore();
    renderNavigation("/past_meets?pastPageSize=5&pastCursorTrail=old-group-cursor&keep=one", store);

    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-a-old-group-cursor"));
    fireEvent.click(screen.getByRole("button", { name: "Change Group" }));

    await waitFor(() => expect(screen.getByRole("status")).toBeTruthy());
    expect(screen.getByText("Page 1")).toBeTruthy();
    expect(screen.getByTestId("meet-ids").textContent).toBe("");
    expect(screen.getByRole("button", { name: "Older" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Newer" })).toBeDisabled();
    expect(screen.getByTestId("location-search").textContent).toContain("keep=one");
    expect(screen.getByTestId("location-search").textContent).not.toContain("pastCursorTrail");
    expect(requestLastOrdersMock).toHaveBeenLastCalledWith("api/meets/group-b/past", expect.objectContaining({ query: { limit: "5" } }));

    await act(async () => resolveGroupB(pastMeetResponse("group-b", null)));
    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-b-first"));
  });

  it("recovers an invalid cursor by requesting the first page", async () => {
    requestLastOrdersMock.mockImplementation((path, options) => {
      if (options.query.before === "expired") {
        return Promise.reject({ code: "invalid_cursor", message: "The past-Meets cursor is invalid." });
      }
      return Promise.resolve(pastMeetResponse("group-a", null));
    });
    renderNavigation("/past_meets?pastPageSize=10&pastCursorTrail=expired");

    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-a-first"));
    expect(screen.getByTestId("location-search").textContent).not.toContain("pastCursorTrail");
    expect(requestLastOrdersMock).toHaveBeenLastCalledWith("api/meets/group-a/past", expect.objectContaining({ query: { limit: "10" } }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("keeps temporary errors retryable without changing the URL position", async () => {
    requestLastOrdersMock
      .mockRejectedValueOnce({ code: "past_meets_unavailable", message: "Temporarily unavailable." })
      .mockResolvedValueOnce(pastMeetResponse("group-a", "position"));
    renderNavigation("/past_meets?pastPageSize=5&pastCursorTrail=position&keep=one");

    expect(await screen.findByRole("alert")).toHaveTextContent("Temporarily unavailable.");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-a-position"));
    expect(screen.getByTestId("location-search").textContent).toContain("pastCursorTrail=position");
    expect(screen.getByTestId("location-search").textContent).toContain("keep=one");
  });

  it("refreshes results when the London date changes", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-03-29T22:59:30.000Z"));
    requestLastOrdersMock.mockResolvedValue(pastMeetResponse("group-a", null));
    renderNavigation();

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
  });

  it("ignores a late response from the previous Group", async () => {
    let resolveGroupA;
    requestLastOrdersMock.mockImplementation((path) => {
      const groupId = decodeURIComponent(path.split("/")[2]);
      if (groupId === "group-a") {
        return new Promise((resolve) => { resolveGroupA = resolve; });
      }
      return Promise.resolve(pastMeetResponse(groupId, null));
    });
    const store = createStore();
    renderNavigation("/past_meets", store);
    await waitFor(() => expect(resolveGroupA).toBeTypeOf("function"));

    fireEvent.click(screen.getByRole("button", { name: "Change Group" }));
    await waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledTimes(2));
    expect(requestLastOrdersMock.mock.calls[0][1].signal.aborted).toBe(true);
    await waitFor(() => expect(screen.getByTestId("meet-ids").textContent).toBe("group-b-first"));
    await act(async () => resolveGroupA(pastMeetResponse("group-a", null)));
    expect(screen.getByTestId("meet-ids").textContent).toBe("group-b-first");
    expect(screen.queryByRole("status")).toBeNull();
  });
});