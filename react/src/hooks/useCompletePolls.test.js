// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useCompletePolls } from "./useCompletePolls";
import { completeMeetVoting } from "../dbtools/polls";

const { requestLastOrdersMock } = vi.hoisted(() => ({
  requestLastOrdersMock: vi.fn(),
}));

vi.mock("../dbtools/polls", () => {
  return {
    completeMeetVoting: vi.fn(async () => undefined),
  };
});

vi.mock("../permissions", () => {
  return {
    getUserFacingErrorMessage: vi.fn(() => "Unable to complete this poll."),
  };
});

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

vi.mock("../utils/notify", () => {
  return {
    notifyError: vi.fn(),
  };
});

describe("useCompletePolls", () => {
  it("blocks completion until food lookup succeeds and persists the Poll date", async () => {
    requestLastOrdersMock.mockReset();
    requestLastOrdersMock.mockRejectedValueOnce(new Error("Venue food information unavailable."));
    requestLastOrdersMock.mockResolvedValueOnce({ food: false });
    const pollData = { meets: { "poll-1": { date: "2026-12-24", venues: { "pub-1": { name: "The Maypole" } } } } };
    const venues = { "pub-1": { name: "The Maypole", venueType: "pub", food: true } };
    const refreshVenues = vi.fn();
    const { result } = renderHook(() => useCompletePolls(pollData, venues, true, refreshVenues));

    act(() => {
      result.current.completeHandler("pub-1", "The Maypole", "poll-1");
    });

    await waitFor(() => expect(result.current.foodLookupError).toBe("Venue food information unavailable."));
    expect(result.current.venueHasFood).toBe(false);

    await act(async () => result.current.completeThePoll());
    expect(completeMeetVoting).not.toHaveBeenCalled();

    act(() => result.current.retryFoodLookup());
    await waitFor(() => expect(result.current.foodLookupError).toBe(null));

    await act(async () => result.current.completeThePoll());

    expect(completeMeetVoting).toHaveBeenCalledWith("pub-1", "poll-1", "2026-12-24", undefined, undefined);
    expect(refreshVenues).toHaveBeenCalledOnce();
  });

  it("defaults restaurant time to 18:30 when a restaurant is selected later", () => {
    const pollData = {
      meets: {
        "poll-1": {
          venues: {
            "pub-1": { name: "The Maypole" },
          },
        },
      },
    };

    const venues = {
      "pub-1": { name: "The Maypole", venueType: "pub" },
      "restaurant-1": { name: "Pizza Town", venueType: "restaurant" },
    };

    const { result } = renderHook(() => useCompletePolls(pollData, venues, true));

    act(() => {
      result.current.completeHandler("pub-1", "The Maypole", "poll-1");
    });

    expect(result.current.restaurantTime).toBe("");

    act(() => {
      result.current.setRestaurantChoice("restaurant-1");
    });

    expect(result.current.chosenRestaurantId).toBe("restaurant-1");
    expect(result.current.restaurantTime).toBe("18:30");
  });

  it("clears restaurant time when no restaurant is selected", () => {
    const pollData = {
      meets: {
        "poll-1": {
          venues: {
            "pub-1": { name: "The Maypole" },
            "restaurant-1": { name: "Pizza Town" },
          },
        },
      },
    };

    const venues = {
      "pub-1": { name: "The Maypole", venueType: "pub" },
      "restaurant-1": { name: "Pizza Town", venueType: "restaurant" },
    };

    const { result } = renderHook(() => useCompletePolls(pollData, venues, true));

    act(() => {
      result.current.completeHandler("pub-1", "The Maypole", "poll-1");
    });

    expect(result.current.chosenRestaurantId).toBe("restaurant-1");
    expect(result.current.restaurantTime).toBe("18:30");

    act(() => {
      result.current.setRestaurantChoice("");
    });

    expect(result.current.chosenRestaurantId).toBe("");
    expect(result.current.restaurantTime).toBe("");
  });
});