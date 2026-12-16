// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

const { requestLastOrdersMock } = vi.hoisted(() => ({
  requestLastOrdersMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
  requestLastOrders: requestLastOrdersMock,
}));

vi.mock("./useVenueDiscovery", () => ({
  useVenueDiscovery: vi.fn(() => ({
    options: [],
    nextCursor: null,
    isLoading: false,
    errorMessage: null,
    loadMore: vi.fn(),
    retry: vi.fn(),
  })),
}));

vi.mock("../dbtools/polls", () => ({
  rescheduleMeet: vi.fn(async () => undefined),
}));

vi.mock("../permissions", () => ({
  getUserFacingErrorMessage: vi.fn(() => "Unable to reschedule this meet."),
}));

vi.mock("../utils/notify", () => ({ notifyError: vi.fn() }));

import { useRescheduleMeet } from "./useRescheduleMeet";

describe("useRescheduleMeet", () => {
  it("loads current food information on opening and exposes a retryable failure", async () => {
    requestLastOrdersMock.mockRejectedValueOnce(new Error("Venue food information unavailable."));
    const venues = { "venue-1": { name: "The Maypole", venueType: "pub", food: true } };
    const { result } = renderHook(() => useRescheduleMeet(venues, true));

    act(() => {
      result.current.openRescheduleModal("meet-1", "venue-1", null, null);
    });

    await vi.waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledWith(
      "api/venues/venue-1",
      expect.objectContaining({ method: "GET", allowAnonymous: true }),
    ));
    await waitFor(() => expect(result.current.foodLookupError).toBe("Venue food information unavailable."));
    expect(result.current.selectedVenueHasFood).toBe(false);
  });
});
