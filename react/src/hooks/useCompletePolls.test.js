// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useCompletePolls } from "./useCompletePolls";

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
  it("fetches current food information when completion opens and exposes lookup failures", async () => {
    requestLastOrdersMock.mockRejectedValueOnce(new Error("Venue food information unavailable."));
    const pollData = { meets: { "poll-1": { venues: { "pub-1": { name: "The Maypole" } } } } };
    const venues = { "pub-1": { name: "The Maypole", venueType: "pub", food: true } };
    const { result } = renderHook(() => useCompletePolls(pollData, venues, true));

    act(() => {
      result.current.completeHandler("pub-1", "The Maypole", "poll-1");
    });

    await vi.waitFor(() => expect(requestLastOrdersMock).toHaveBeenCalledWith(
      "api/venues/pub-1",
      expect.objectContaining({ method: "GET", allowAnonymous: true }),
    ));
    await waitFor(() => expect(result.current.foodLookupError).toBe("Venue food information unavailable."));
    expect(result.current.venueHasFood).toBe(false);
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