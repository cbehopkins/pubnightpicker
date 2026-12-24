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
import { rescheduleMeet } from "../dbtools/polls";

describe("useRescheduleMeet", () => {
  it("persists the selected Venue and restaurant when rescheduling a Meet", async () => {
    requestLastOrdersMock.mockReset();
    requestLastOrdersMock.mockResolvedValueOnce({ food: false });
    requestLastOrdersMock.mockResolvedValueOnce({ food: true });
    const venues = {
      "venue-1": { name: "The Maypole", venueType: "pub" },
      "venue-2": { name: "The Crown", venueType: "pub" },
      "restaurant-1": { name: "Pizza Town", venueType: "restaurant" },
    };
    const refreshVenues = vi.fn();
    const { result } = renderHook(() => useRescheduleMeet(venues, true, refreshVenues));

    act(() => {
      result.current.openRescheduleModal("meet-1", "venue-1", null, null);
    });
    await waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledTimes(1));

    act(() => {
      result.current.setSelectedVenue("venue-2");
    });
    await waitFor(() => expect(result.current.selectedVenueHasFood).toBe(true));

    act(() => result.current.setRestaurantChoice("restaurant-1"));
    expect(result.current.restaurantTime).toBe("18:30");

    await act(async () => result.current.saveReschedule());

    expect(rescheduleMeet).toHaveBeenCalledWith("meet-1", "venue-1", "venue-2", "restaurant-1", "18:30");
    expect(refreshVenues).toHaveBeenCalledOnce();
  });
});
