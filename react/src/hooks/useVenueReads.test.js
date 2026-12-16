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
  it("does not request the catalogue for an empty page", async () => {
    const { result } = renderHook(() => useVenueReads([]));

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(requestLastOrdersMock).not.toHaveBeenCalled();
    expect(result.current.venues).toEqual({});
  });

  it("loads only referenced Venues and reuses a shared reference", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({ id: "venue-a", name: "The A", venue_type: "pub" })
      .mockResolvedValueOnce({ id: "venue-b", name: "The B", venue_type: "restaurant" });

    const { result } = renderHook(() => useVenueReads(["venue-a", "venue-b", "venue-a"]));

    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
    expect(requestLastOrdersMock).toHaveBeenCalledWith("api/venues/venue-a", expect.objectContaining({
      method: "GET",
      allowAnonymous: true,
    }));
    expect(requestLastOrdersMock).toHaveBeenCalledWith("api/venues/venue-b", expect.objectContaining({
      method: "GET",
      allowAnonymous: true,
    }));
  });

  it("keeps other Venues usable when one lookup fails and retries it", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({ id: "venue-a", name: "The A", venue_type: "pub" })
      .mockRejectedValueOnce(new Error("Venue outage"));

    const { result } = renderHook(() => useVenueReads(["venue-a", "venue-b"]));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    expect(result.current.venues["venue-a"].name).toBe("The A");
    expect(result.current.errorMessage).toContain("venue-b");

    requestLastOrdersMock.mockRejectedValueOnce(new Error("Still unavailable"));
    await act(async () => {
      await result.current.retry();
    });

    expect(requestLastOrdersMock).toHaveBeenCalled();
  });

  it("reloads all references on explicit refresh but not on ordinary rerender", async () => {
    requestLastOrdersMock
      .mockResolvedValueOnce({ id: "venue-a", name: "The Old Name", venue_type: "pub" })
      .mockResolvedValueOnce({ id: "venue-a", name: "The New Name", venue_type: "pub" });

    const { result, rerender } = renderHook(() => useVenueReads(["venue-a"]));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    rerender();
    expect(requestLastOrdersMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      await result.current.refresh(true);
    });

    expect(result.current.venues["venue-a"].name).toBe("The New Name");
  });
});
