// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ActivePolls from "./ActivePolls";

const {
  completePollMock,
  useActiveMeetsMock,
  useOpenMeetsMock,
  useSelectorMock,
  useVenuesMock,
  useVenueReadsMock,
  useRoleMock,
  activePollPropsMock,
} = vi.hoisted(() => {
  return {
    completePollMock: vi.fn(async () => undefined),
    useActiveMeetsMock: vi.fn(),
    useOpenMeetsMock: vi.fn(),
    useSelectorMock: vi.fn(),
    useVenuesMock: vi.fn(),
    useVenueReadsMock: vi.fn(),
    useRoleMock: vi.fn(),
    activePollPropsMock: vi.fn(),
  };
});

vi.mock("../../dbtools/polls", () => {
  return {
    completeMeetVoting: completePollMock,
  };
});

vi.mock("../../hooks/useMeets", () => {
  return {
    useActiveMeets: useActiveMeetsMock,
    useOpenMeets: useOpenMeetsMock,
  };
});

vi.mock("react-redux", () => ({
  useSelector: useSelectorMock,
}));

vi.mock("../../hooks/useVenues", () => {
  return {
    default: useVenuesMock,
  };
});

vi.mock("../../hooks/useVenueReads", () => ({
  useVenueReads: useVenueReadsMock,
}));

vi.mock("../../hooks/useRole", () => {
  return {
    default: useRoleMock,
  };
});

vi.mock("../../utils/lastOrdersApi", () => ({
  requestLastOrders: vi.fn(async (path) => {
    const venues = useVenuesMock() || {};
    if (path === "api/venues") {
      return {
        venues: Object.entries(venues)
          .filter(([, venue]) => venue.venueType === "restaurant")
          .map(([id, venue]) => ({ id, ...venue })),
        next_cursor: null,
      };
    }
    return venues[path.replace("api/venues/", "")] || {};
  }),
}));

vi.mock("../../firebase", () => {
  throw new Error("ActivePolls unit tests must not initialise Firebase.");
});

vi.mock("../UI/NewPoll", () => {
  return {
    default: () => <div data-testid="new-poll" />,
  };
});

vi.mock("../UI/ActivePoll", () => {
  function MockActivePoll(props) {
    activePollPropsMock(props);
    const { on_complete, poll_id, poll_data } = props;
    const [mode, setMode] = useState("vote");
    return (
      <div>
        <span>{poll_data.date}</span>
        <span data-testid="active-poll-mode">{mode}</span>
        <button onClick={() => setMode("edit")}>Edit poll mode</button>
        <button onClick={() => on_complete("selected-venue", "Selected Venue", poll_id)}>
          trigger-complete
        </button>
      </div>
    );
  }
  return { default: MockActivePoll };
});

vi.mock("./CompletePollModal", () => {
  return {
    default: ({ availableRestaurants, venueHasFood, foodLookupLoading, foodLookupError, onRestaurantChange, onRestaurantTimeChange, onConfirm, onCancel }) => {
      return (
        <div data-testid="complete-poll-modal">
          {!venueHasFood && availableRestaurants.length > 1 && (
            <button onClick={() => onRestaurantChange("r2")}>pick-r2</button>
          )}
          <button onClick={() => onRestaurantTimeChange("19:00")}>set-time-19-00</button>
          <button disabled={foodLookupLoading || Boolean(foodLookupError)} onClick={onConfirm}>confirm-complete</button>
          <button onClick={onCancel}>cancel-complete</button>
        </div>
      );
    },
  };
});

function createPollData(poll) {
  return {
    meets: {
      "poll-1": poll,
    },
    dates: new Set([poll.date || "2026-03-30"]),
    *sortedByDate() {
      yield ["poll-1", poll];
    },
  };
}

describe("ActivePolls", () => {
  beforeEach(() => {
    completePollMock.mockReset();
    completePollMock.mockResolvedValue(undefined);
    useActiveMeetsMock.mockReset();
    useOpenMeetsMock.mockReset();
    useSelectorMock.mockReset();
    useVenuesMock.mockReset();
    useVenueReadsMock.mockReset();
    useVenueReadsMock.mockImplementation(() => ({
      venues: useVenuesMock(),
      isLoading: false,
      isStale: false,
      errorMessage: null,
      retry: vi.fn(),
      refresh: vi.fn(async () => undefined),
    }));
    useRoleMock.mockReset();
    activePollPropsMock.mockReset();
    useRoleMock.mockImplementation((roleName) => {
      if (roleName === "canCompletePoll") {
        return true;
      }
      return false;
    });
    useSelectorMock.mockImplementation((select) => select({
      auth: { uid: "user-1" },
      group: { groupId: "group-a" },
    }));
    useOpenMeetsMock.mockImplementation((groupId, userId) => ({
      meetData: groupId && userId ? useActiveMeetsMock() : createPollData({}),
      isLoading: false,
      isStale: false,
      errorMessage: null,
      retry: vi.fn(),
    }));
  });

  afterEach(() => {
    cleanup();
  });

  it("shows an overdue incomplete Meet in Active Polls", () => {
    useActiveMeetsMock.mockReturnValue(createPollData({ date: "2020-01-01", votingCompleted: false, venues: {} }));
    useVenuesMock.mockReturnValue({});

    render(<ActivePolls />);

    expect(screen.getByRole("heading", { name: "Active Polls" })).toBeTruthy();
    expect(screen.getByText("2020-01-01")).toBeTruthy();
    expect(useOpenMeetsMock).toHaveBeenCalledWith("group-a", "user-1");
  });

  it("shows Venue API loading and retryable failure independently of Open Meets", () => {
    const retry = vi.fn();
    useActiveMeetsMock.mockReturnValue(createPollData({}));
    useVenuesMock.mockReturnValue({});
    useVenueReadsMock.mockReturnValue({
      venues: {},
      isLoading: false,
      isStale: true,
      errorMessage: "Unable to load Venues.",
      retry,
      refresh: vi.fn(),
    });

    render(<ActivePolls />);

    expect(screen.getByText("Unable to load Venues.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("shows a retryable open-Meets stream error without hiding Meet creation", () => {
    const retry = vi.fn();
    useActiveMeetsMock.mockReturnValue(createPollData({}));
    useOpenMeetsMock.mockReturnValue({
      meetData: createPollData({}), isLoading: false, isStale: false,
      errorMessage: "Open Meets are temporarily unavailable.", retry,
    });
    useRoleMock.mockImplementation((roleName) => roleName === "canCreatePoll");
    useVenuesMock.mockReturnValue({});

    render(<ActivePolls />);

    expect(screen.getByRole("alert").textContent).toContain("Open Meets are temporarily unavailable.");
    expect(screen.getByTestId("new-poll")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("passes the Meet and Venue models to each active poll", () => {
    const meet = { date: "2026-03-30", venues: { v1: { name: "Venue 1" } } };
    const venues = { v1: { name: "Venue 1", dogFriendly: true } };
    useActiveMeetsMock.mockReturnValue(createPollData(meet));
    useVenuesMock.mockReturnValue(venues);

    render(<ActivePolls />);

    expect(activePollPropsMock).toHaveBeenLastCalledWith(expect.objectContaining({
      poll_id: "poll-1",
      poll_data: meet,
      venues,
    }));
  });

  it("keeps the active poll mounted when its streamed model updates", () => {
    const poll = { date: "2026-03-30", venues: { "venue-1": true } };
    useActiveMeetsMock.mockReturnValue(createPollData(poll));
    useVenuesMock.mockReturnValue({});

    const { rerender } = render(<ActivePolls />);
    fireEvent.click(screen.getByRole("button", { name: "Edit poll mode" }));
    expect(screen.getByTestId("active-poll-mode").textContent).toBe("edit");

    useActiveMeetsMock.mockReturnValue(createPollData({
      ...poll,
      venues: { ...poll.venues, "venue-2": true },
    }));
    rerender(<ActivePolls />);

    expect(screen.getByTestId("active-poll-mode").textContent).toBe("edit");
  });

  it("does not start completion without permission", () => {
    useRoleMock.mockReturnValue(false);
    useActiveMeetsMock.mockReturnValue(createPollData({ date: "2026-03-30", venues: {} }));
    useVenuesMock.mockReturnValue({});

    render(<ActivePolls />);

    fireEvent.click(screen.getByText("trigger-complete"));

    expect(screen.queryByTestId("complete-poll-modal")).toBeNull();
    expect(completePollMock).not.toHaveBeenCalled();
  });

  it("completes without restaurant when no restaurants exist on the poll", async () => {
    useActiveMeetsMock.mockReturnValue(createPollData({
      date: "2026-03-30",
      venues: {
        "selected-venue": { name: "The Maypole" },
      },
    }));
    useVenuesMock.mockReturnValue({
      "selected-venue": { name: "The Maypole", venueType: "pub" },
    });
    const refresh = vi.fn(async () => undefined);
    useVenueReadsMock.mockReturnValue({
      venues: { "selected-venue": { name: "The Maypole", venueType: "pub" } },
      isLoading: false,
      isStale: false,
      errorMessage: null,
      retry: vi.fn(),
      refresh,
    });

    render(<ActivePolls />);

    fireEvent.click(screen.getByText("trigger-complete"));
    await waitFor(() => expect(screen.getByText("confirm-complete").disabled).toBe(false));
    fireEvent.click(screen.getByText("confirm-complete"));

    await waitFor(() => {
      expect(completePollMock).toHaveBeenCalledWith("selected-venue", "poll-1", "2026-03-30", undefined, undefined);
      expect(refresh).toHaveBeenCalledOnce();
    });
  });

  it("auto-selects the single restaurant and includes it in completion", async () => {
    useActiveMeetsMock.mockReturnValue(createPollData({
      date: "2026-03-30",
      venues: {
        "selected-venue": { name: "The Maypole" },
        r1: { name: "Bistro 12" },
      },
    }));
    useVenuesMock.mockReturnValue({
      "selected-venue": { name: "The Maypole", venueType: "pub" },
      r1: { name: "Bistro 12", venueType: "restaurant" },
    });

    render(<ActivePolls />);

    fireEvent.click(screen.getByText("trigger-complete"));
    await waitFor(() => expect(screen.getByText("confirm-complete").disabled).toBe(false));
    fireEvent.click(screen.getByText("confirm-complete"));

    await waitFor(() => {
      expect(completePollMock).toHaveBeenCalledWith("selected-venue", "poll-1", "2026-03-30", "r1", "18:30");
    });
  });

  it("allows no restaurant or an explicit restaurant choice when multiple restaurants exist", async () => {
    useActiveMeetsMock.mockReturnValue(createPollData({
      date: "2026-03-30",
      venues: {
        "selected-venue": { name: "The Maypole" },
        r1: { name: "Bistro 12" },
        r2: { name: "Pasta House" },
      },
    }));
    useVenuesMock.mockReturnValue({
      "selected-venue": { name: "The Maypole", venueType: "pub" },
      r1: { name: "Bistro 12", venueType: "restaurant" },
      r2: { name: "Pasta House", venueType: "restaurant" },
    });

    render(<ActivePolls />);

    fireEvent.click(screen.getByText("trigger-complete"));
    await waitFor(() => expect(screen.getByText("confirm-complete").disabled).toBe(false));
    fireEvent.click(screen.getByText("confirm-complete"));

    await waitFor(() => {
      expect(completePollMock).toHaveBeenCalledWith("selected-venue", "poll-1", "2026-03-30", undefined, undefined);
    });

    completePollMock.mockClear();

    fireEvent.click(screen.getByText("trigger-complete"));
    fireEvent.click(screen.getByText("pick-r2"));
    await waitFor(() => expect(screen.getByText("confirm-complete").disabled).toBe(false));
    fireEvent.click(screen.getByText("confirm-complete"));

    await waitFor(() => {
      expect(completePollMock).toHaveBeenCalledWith("selected-venue", "poll-1", "2026-03-30", "r2", "18:30");
    });
  });

  it("persists a user-updated restaurant meetup time", async () => {
    useActiveMeetsMock.mockReturnValue(createPollData({
      date: "2026-03-30",
      venues: {
        "selected-venue": { name: "The Maypole" },
        r1: { name: "Bistro 12" },
      },
    }));
    useVenuesMock.mockReturnValue({
      "selected-venue": { name: "The Maypole", venueType: "pub" },
      r1: { name: "Bistro 12", venueType: "restaurant" },
    });

    render(<ActivePolls />);

    fireEvent.click(screen.getByText("trigger-complete"));
    fireEvent.click(screen.getByText("set-time-19-00"));
    await waitFor(() => expect(screen.getByText("confirm-complete").disabled).toBe(false));
    fireEvent.click(screen.getByText("confirm-complete"));

    await waitFor(() => {
      expect(completePollMock).toHaveBeenCalledWith("selected-venue", "poll-1", "2026-03-30", "r1", "19:00");
    });
  });
});
