// @vitest-environment jsdom

import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { requestLastOrdersMock } = vi.hoisted(() => ({
  requestLastOrdersMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
  requestLastOrders: requestLastOrdersMock,
}));

import { useVenueReads } from "./useVenueReads";

beforeEach(() => {
  requestLastOrdersMock.mockReset();
});

afterEach(() => {
  cleanup();
});

describe("useVenueReads", () => {
  it("loads every paginated venue page and exposes loading and retry state", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({
        venues: [{ id: "venue-a", name: "The A", venue_type: "pub" }],
        next_cursor: "page-2",
      })
      .mockResolvedValueOnce({
        venues: [{ id: "venue-b", name: "The B", venue_type: "restaurant" }],
        next_cursor: null,
      });

    const { result } = renderHook(() => useVenueReads());

    expect(result.current.isLoading).toBe(true);

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(requestLastOrdersMock).toHaveBeenNthCalledWith(1, "api/venues", expect.objectContaining({
      method: "GET",
      allowAnonymous: true,
      query: { limit: "100" },
    }));
    expect(requestLastOrdersMock).toHaveBeenNthCalledWith(2, "api/venues", expect.objectContaining({
      method: "GET",
      allowAnonymous: true,
      query: { limit: "100", cursor: "page-2" },
    }));
    expect(result.current.venues).toEqual({
      "venue-a": { name: "The A", venueType: "pub" },
      "venue-b": { name: "The B", venueType: "restaurant" },
    });
    expect(result.current.errorMessage).toBeNull();
  });

  it("loads again when re-entering after the hook was unmounted", async () => {
    requestLastOrdersMock.mockResolvedValue({
      venues: [{ id: "venue-a", name: "The A", venue_type: "pub" }],
      next_cursor: null,
    });

    const first = renderHook(() => useVenueReads());
    await waitFor(() => expect(first.result.current.isLoading).toBe(false));
    first.unmount();

    const second = renderHook(() => useVenueReads());
    await waitFor(() => expect(second.result.current.isLoading).toBe(false));

    expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
  });

  it("replaces stale Venue entries after a mutation-equivalent refresh", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({
        venues: [
          { id: "venue-a", name: "The Old Name", venue_type: "pub" },
          { id: "venue-b", name: "Deleted later", venue_type: "pub" },
        ],
        next_cursor: null,
      })
      .mockResolvedValueOnce({
        venues: [{ id: "venue-a", name: "The New Name", venue_type: "restaurant" }],
        next_cursor: null,
      });

    const { result } = renderHook(() => useVenueReads());
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.refresh();
    });

    expect(result.current.venues).toEqual({
      "venue-a": { name: "The New Name", venueType: "restaurant" },
    });
    expect(result.current.venues).not.toHaveProperty("venue-b");
  });

  it("keeps a prior snapshot stale and retries a failed read", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({
        venues: [{ id: "venue-a", name: "The A", venue_type: "pub" }],
        next_cursor: null,
      })
      .mockRejectedValueOnce(new Error("Unable to read venues"))
      .mockResolvedValueOnce({
        venues: [{ id: "venue-a", name: "The A Updated", venue_type: "pub" }],
        next_cursor: null,
      });

    const { result } = renderHook(() => useVenueReads());

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    await act(async () => {
      await result.current.refresh();
    });

    expect(result.current.isStale).toBe(true);
    expect(result.current.errorMessage).toBe("Unable to read venues");

    await act(async () => {
      await result.current.retry();
    });

    await waitFor(() => expect(result.current.venues["venue-a"].name).toBe("The A Updated"));
    expect(result.current.isStale).toBe(false);
    expect(result.current.errorMessage).toBeNull();
  });
});
