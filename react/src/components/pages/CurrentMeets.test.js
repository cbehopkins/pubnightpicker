// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import CurrentMeets, { PastMeets } from "./CurrentMeets";

const {
  reschedulePollMock,
  deletePollMock,
  useCurrentMeetsMock,
  usePastMeetNavigationMock,
  useVenuesMock,
  useVenueReadsMock,
  useVotesMock,
  useAttendanceMock,
  useRoleMock,
  useAdminMock,
  useSelectorMock,
  setAttendanceStatusMock,
  clearAttendanceMock,
  runAttendanceActionMock,
  notifyErrorMock,
  currentGroup,
} = vi.hoisted(() => {
  return {
    reschedulePollMock: vi.fn(async () => undefined),
    deletePollMock: vi.fn(async () => undefined),
    useCurrentMeetsMock: vi.fn(),
    usePastMeetNavigationMock: vi.fn(),
    useVenuesMock: vi.fn(),
    useVenueReadsMock: vi.fn(),
    useVotesMock: vi.fn(),
    useAttendanceMock: vi.fn(),
    useRoleMock: vi.fn(),
    useAdminMock: vi.fn(),
    useSelectorMock: vi.fn(),
    setAttendanceStatusMock: vi.fn(async () => undefined),
    clearAttendanceMock: vi.fn(async () => undefined),
    runAttendanceActionMock: vi.fn(async (fn) => fn()),
    notifyErrorMock: vi.fn(),
    currentGroup: { value: "group-a" },
  };
});

vi.mock("../../dbtools/polls", () => {
  return {
    deleteMeet: deletePollMock,
    rescheduleMeet: reschedulePollMock,
  };
});

vi.mock("../../hooks/useMeets", () => {
  return {
    useCurrentMeets: useCurrentMeetsMock,
  };
});

vi.mock("../../hooks/usePastMeetNavigation", () => ({
  usePastMeetNavigation: (...args) => ({
    pageNumber: 1,
    pageSize: 5,
    hasPreviousPage: false,
    setPageSize: vi.fn(),
    goToOlderPage: vi.fn(),
    goToNewerPage: vi.fn(),
    ...usePastMeetNavigationMock(...args),
  }),
}));

vi.mock("../../hooks/useVenues", () => {
  return {
    default: useVenuesMock,
  };
});

vi.mock("../../hooks/useVenueReads", () => ({
  useVenueReads: useVenueReadsMock,
}));

vi.mock("../../hooks/useVotes", () => {
  return {
    default: useVotesMock,
  };
});

vi.mock("../../hooks/useAttendance", () => {
  return {
    default: useAttendanceMock,
  };
});

vi.mock("../../hooks/useRole", () => {
  return {
    default: useRoleMock,
  };
});

vi.mock("../../hooks/useAdmin", () => {
  return {
    default: useAdminMock,
  };
});

vi.mock("../../hooks/useUserPrivateData", () => ({ default: () => null }));

vi.mock("./MeetChatModal", () => ({ default: () => null }));

vi.mock("../../utils/lastOrdersApi", () => ({
  requestLastOrders: vi.fn(async (path, options) => {
    const venues = useVenuesMock() || {};
    if (path === "api/venues") {
      return {
        venues: Object.entries(venues)
          .filter(([, venue]) => venue.venueType === options.query.venue_type)
          .map(([id, venue]) => ({ id, ...venue })),
        next_cursor: null,
      };
    }
    return venues[path.replace("api/venues/", "")] || {};
  }),
}));

vi.mock("../../firebase", () => {
  throw new Error("CurrentMeets unit tests must not initialise Firebase.");
});

vi.mock("react-redux", () => {
  return {
    useSelector: useSelectorMock,
  };
});

vi.mock("../../utils/attendance", () => {
  return {
    runAttendanceAction: runAttendanceActionMock,
  };
});

vi.mock("../../utils/notify", () => ({ notifyError: notifyErrorMock }));

vi.mock("../UI/AttendanceActions", () => {
  return {
    default: ({ onSetStatus, onClear }) => {
      return (
        <div data-testid="attendance-actions">
          <button onClick={() => onSetStatus("canCome")}>set-status</button>
          <button onClick={onClear}>clear-status</button>
        </div>
      );
    },
  };
});

vi.mock("../UI/ShowAttendance", () => {
  return {
    default: () => <div data-testid="show-attendance" />,
  };
});

vi.mock("../UI/ConfirmModal", () => {
  return {
    default: () => <div data-testid="confirm-modal" />,
    QuestionRender: ({ children }) => <div>{children}</div>,
  };
});

vi.mock("../UI/Modal", () => {
  return {
    default: ({ children }) => <div>{children}</div>,
  };
});

function createFuturePollData(pollValue) {
  return {
    *sortedByDate() {
      yield ["poll-1", pollValue];
    },
  };
}

function createPastPollData(pollValue) {
  const value = {
    selectedVenueSummary: {
      id: pollValue.selectedVenueId,
      status: "active",
      name: "The Maypole",
      image: "https://img.example.com/maypole.png",
    },
    ...pollValue,
  };
  return {
    meets: { "poll-1": value },
    *sortedByDate() {
      yield ["poll-1", value];
    },
  };
}

describe("CurrentMeets", () => {
  beforeEach(() => {
    useCurrentMeetsMock.mockReset();
    usePastMeetNavigationMock.mockReset();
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
    useVotesMock.mockReset();
    useAttendanceMock.mockReset();
    useRoleMock.mockReset();
    useAdminMock.mockReset();
    useSelectorMock.mockReset();
    currentGroup.value = "group-a";
    reschedulePollMock.mockReset();
    deletePollMock.mockReset();
    setAttendanceStatusMock.mockReset();
    clearAttendanceMock.mockReset();
    runAttendanceActionMock.mockReset();
    notifyErrorMock.mockReset();

    runAttendanceActionMock.mockImplementation(async (fn) => fn());
    useSelectorMock.mockImplementation((selector) => selector({
      auth: { uid: "user-1" },
      group: { groupId: currentGroup.value },
    }));
    useVotesMock.mockReturnValue({ optionsById: {}, voterProfiles: {} });
    useAttendanceMock.mockReturnValue({
      attendance: {},
      setAttendanceStatus: setAttendanceStatusMock,
      clearAttendance: clearAttendanceMock,
      setAttendanceForMultipleVenues: vi.fn(),
      setGlobalAttendanceStatus: vi.fn(),
      setEta: vi.fn(),
      clearEta: vi.fn(),
      attendanceProfiles: {},
      isLoading: false,
      errorMessage: "",
    });
    useRoleMock.mockReturnValue(false);
    useAdminMock.mockReturnValue(false);
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "venue-main",
        date: "2026-03-20",
      }),
      hasNextPage: false,
      hasPreviousPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });
  });

  afterEach(() => {
    cleanup();
  });

  it.each([false, true])("subscribes to votes only when voter lists are visible (%s)", (showVoters) => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });
    useRoleMock.mockImplementation((role) => role === "canShowVoters" && showVoters);

    render(<CurrentMeets />);

    expect(useVotesMock).toHaveBeenCalledWith("poll-1", "user-1", showVoters);
    expect(useAttendanceMock).toHaveBeenCalledWith("poll-1", true);
  });

  it("shows Venue API loading and retryable failure independently of Current Meets", () => {
    const retry = vi.fn();
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });
    useVenueReadsMock.mockReturnValue({
      venues: {
        "venue-main": { name: "The Maypole", venueType: "pub" },
      },
      isLoading: false,
      isStale: true,
      errorMessage: "Unable to load Venues.",
      retry,
      refresh: vi.fn(),
    });

    render(<CurrentMeets />);

    expect(screen.getByText("Unable to load Venues.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("offers Meet Chat for a current Meet when chat is permitted", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });
    useRoleMock.mockImplementation((role) => role === "canChat");

    render(<CurrentMeets />);

    expect(screen.getByRole("button", { name: "Meet Chat" })).toBeTruthy();
  });

  it("shows a current Meet without a groupId when the restaurant field is absent", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });

    render(<CurrentMeets />);

    expect(screen.getByRole("heading", { name: "Current Meets" })).toBeTruthy();
    expect(screen.getByText("The Maypole")).toBeTruthy();
    expect(screen.queryByText(/Restaurant:/)).toBeNull();
    expect(screen.getAllByTestId("attendance-actions")).toHaveLength(1);
  });

  it("keeps the last Meet snapshot visible with an independent stream retry state", () => {
    const retry = vi.fn();
    useCurrentMeetsMock.mockReturnValue({
      ...createFuturePollData({ selectedVenueId: "venue-main", date: "2026-03-30" }),
      isLoading: false,
      isStale: true,
      errorMessage: "Current Meets are temporarily unavailable.",
      retry,
    });
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });

    render(<CurrentMeets />);

    expect(screen.getByText("The Maypole")).toBeTruthy();
    expect(screen.getByText("Showing the last received snapshot.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("renders retained details for a soft-deleted selected Venue", () => {
    useCurrentMeetsMock.mockReturnValue({
      ...createFuturePollData({
        selectedVenueId: "venue-deleted",
        selectedVenueSummary: {
          id: "venue-deleted",
          status: "deleted",
          name: "The Old Maypole",
          address: "Old Street",
          website_url: "old-maypole.example.test",
          image_url: null,
        },
        date: "2026-03-30",
      }),
      isLoading: false,
      errorMessage: null,
    });
    useVenuesMock.mockReturnValue({});

    render(<CurrentMeets />);

    expect(screen.getByRole("link", { name: "The Old Maypole" }).getAttribute("href")).toBe("https://old-maypole.example.test");
    expect(screen.getByText("Deleted")).toBeTruthy();
    expect(screen.getByText("Old Street")).toBeTruthy();
  });

  it("displays a domain Venue's website and image on a current Meet", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", website: "example.com", image: "https://img.example.com/maypole.png" },
    });

    render(<CurrentMeets />);

    expect(screen.getByRole("link", { name: "The Maypole" }).getAttribute("href")).toBe("https://example.com");
    expect(screen.getByAltText("What the venue looks like").getAttribute("src")).toBe("https://img.example.com/maypole.png");
  });

  it("displays the selected Venue website and image on a current Meet", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": {
        name: "The Maypole",
        website: "https://example.com/maypole",
        image: "https://img.example.com/maypole.png",
      },
    });

    render(<CurrentMeets />);

    expect(screen.getByRole("link", { name: "The Maypole" }).getAttribute("href")).toBe("https://example.com/maypole");
    expect(screen.getByAltText("What the venue looks like").getAttribute("src")).toBe("https://img.example.com/maypole.png");
  });

  it("shows a separate restaurant section when restaurant field is present", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      restaurantId: "venue-restaurant",
      restaurantTime: "18:30",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
      "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
    });

    render(<CurrentMeets />);

    expect(screen.getByText("The Maypole")).toBeTruthy();
    expect(screen.getByText(/Restaurant:\s*Bistro 12\s*\(18:30\)/)).toBeTruthy();
    expect(screen.getAllByTestId("attendance-actions")).toHaveLength(2);
  });

  it("hides restaurant time when the field is missing", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      restaurantId: "venue-restaurant",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
      "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
    });

    render(<CurrentMeets />);

    expect(screen.getByText(/Restaurant:\s*Bistro 12/)).toBeTruthy();
    expect(screen.queryByText(/18:30/)).toBeNull();
  });

  it("shows stats links for admins on the past meets page", () => {
    useAdminMock.mockReturnValue(true);
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "venue-main",
        date: "2026-03-20",
      }),
      hasNextPage: false,
      hasPreviousPage: false,
      goToNextPage: vi.fn(),
      goToPreviousPage: vi.fn(),
      pageIndex: 0,
      isLoading: false,
    });
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });

    render(
      <MemoryRouter initialEntries={["/past_meets"]}>
        <Routes>
          <Route path="/past_meets" element={<PastMeets />} />
        </Routes>
      </MemoryRouter>
    );

    expect(screen.getByRole("heading", { name: "Past Meets" })).toBeTruthy();
    expect(screen.getByRole("link", { name: /view winning venue stats/i })).toBeTruthy();
    expect(screen.getByRole("link", { name: /view attendance stats/i })).toBeTruthy();
  });

  it("routes attendance actions independently for main venue and restaurant", async () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      restaurantId: "venue-restaurant",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
      "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
    });

    render(<CurrentMeets />);

    const statusButtons = screen.getAllByText("set-status");
    fireEvent.click(statusButtons[0]);
    fireEvent.click(statusButtons[1]);

    await waitFor(() => {
      expect(setAttendanceStatusMock).toHaveBeenCalledWith("venue-main", "canCome");
      expect(setAttendanceStatusMock).toHaveBeenCalledWith("venue-restaurant", "canCome");
    });
  });

  it("does not render restaurant section when restaurant id is missing from venues", () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      restaurantId: "venue-missing",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
    });

    render(<CurrentMeets />);

    expect(screen.queryByText(/Restaurant:/)).toBeNull();
    expect(screen.getAllByTestId("attendance-actions")).toHaveLength(1);
  });

  it("reschedules to any main venue and adds a restaurant", async () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
      "venue-alt": { name: "The Anchor", venueType: "pub" },
      "venue-food": { name: "The Oak", venueType: "pub", food: true },
      "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
      "venue-restaurant-2": { name: "Pizza Town", venueType: "restaurant" },
    });
    const refresh = vi.fn(async () => undefined);
    useVenueReadsMock.mockReturnValue({
      venues: {
        "venue-main": { name: "The Maypole", venueType: "pub" },
        "venue-alt": { name: "The Anchor", venueType: "pub" },
        "venue-food": { name: "The Oak", venueType: "pub", food: true },
        "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
        "venue-restaurant-2": { name: "Pizza Town", venueType: "restaurant" },
      },
      isLoading: false,
      isStale: false,
      errorMessage: null,
      retry: vi.fn(),
      refresh,
    });
    useRoleMock.mockImplementation((roleName) => roleName === "canCompletePoll");

    render(<CurrentMeets />);

    fireEvent.click(screen.getByText("Reschedule Meet"));

    await screen.findByRole("option", { name: "The Anchor" });
    await screen.findByRole("option", { name: "Pizza Town" });
    const selects = screen.getAllByRole("combobox");
    fireEvent.change(selects[0], { target: { value: "venue-alt" } });
    fireEvent.change(selects[1], { target: { value: "venue-restaurant-2" } });
    await waitFor(() => expect(screen.getByText("Save Changes").disabled).toBe(false));
    fireEvent.click(screen.getByText("Save Changes"));

    await waitFor(() => {
      expect(reschedulePollMock).toHaveBeenCalledWith(
        "poll-1",
        "venue-main",
        "venue-alt",
        "venue-restaurant-2",
        "18:30",
      );
      expect(refresh).toHaveBeenCalledOnce();
    });
  });

  it("allows editing only the restaurant while keeping the main venue", async () => {
    useCurrentMeetsMock.mockReturnValue(createFuturePollData({
      selectedVenueId: "venue-main",
      restaurantId: "venue-restaurant",
      restaurantTime: "18:30",
      date: "2026-03-30",
    }));
    useVenuesMock.mockReturnValue({
      "venue-main": { name: "The Maypole", venueType: "pub" },
      "venue-alt": { name: "The Anchor", venueType: "pub" },
      "venue-restaurant": { name: "Bistro 12", venueType: "restaurant" },
      "venue-restaurant-2": { name: "Pizza Town", venueType: "restaurant" },
    });
    useRoleMock.mockImplementation((roleName) => roleName === "canCompletePoll");

    render(<CurrentMeets />);

    fireEvent.click(screen.getByText("Reschedule Meet"));

    await screen.findByRole("option", { name: "Pizza Town" });
    const selects = screen.getAllByRole("combobox");
    fireEvent.change(selects[1], { target: { value: "venue-restaurant-2" } });
    await waitFor(() => expect(screen.getByText("Save Changes").disabled).toBe(false));
    fireEvent.click(screen.getByText("Save Changes"));

    await waitFor(() => {
      expect(reschedulePollMock).toHaveBeenCalledWith(
        "poll-1",
        "venue-main",
        "venue-main",
        "venue-restaurant-2",
        "18:30",
      );
    });
  });
});

describe("PastMeets", () => {
  beforeEach(() => {
    usePastMeetNavigationMock.mockReset();
    useVenuesMock.mockReset();
  });

  afterEach(() => {
    cleanup();
  });

  function renderPastMeets(initialEntry = "/past_meets") {
    return render(
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          <Route path="/past_meets" element={<PastMeets />} />
        </Routes>
      </MemoryRouter>
    );
  }

  it("notifies when removing ETA from a Past Meet fails", async () => {
    const error = new Error("Attendance is temporarily unavailable.");
    const clearEtaMock = vi.fn(async () => { throw error; });
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({ selectedVenueId: "venue-main", date: "2026-03-20" }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });
    useAttendanceMock.mockReturnValue({
      attendance: { "venue-main": { eta: { "user-1": "19:15" } } },
      setAttendanceStatus: vi.fn(),
      clearAttendance: vi.fn(),
      setAttendanceForMultipleVenues: vi.fn(),
      setGlobalAttendanceStatus: vi.fn(),
      setEta: vi.fn(),
      clearEta: clearEtaMock,
      attendanceProfiles: {},
      isLoading: false,
      errorMessage: "",
    });

    renderPastMeets();
    fireEvent.click(screen.getByRole("button", { name: "Remove ETA" }));

    await waitFor(() => expect(notifyErrorMock).toHaveBeenCalledWith(error.message));
    expect(clearEtaMock).toHaveBeenCalledWith("venue-main");
  });

  it("passes a numeric page size to navigation when changed", () => {
    const setPageSize = vi.fn();
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({ selectedVenueId: "venue-main", date: "2026-03-20" }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
      setPageSize,
    });

    renderPastMeets();

    fireEvent.change(screen.getByRole("combobox"), { target: { value: "10" } });

    expect(setPageSize).toHaveBeenCalledWith(10);
  });

  it("shows a retry control for temporary Past Meets API failures", () => {
    const retry = vi.fn();
    usePastMeetNavigationMock.mockReturnValue({
      meetData: { meets: {} },
      hasNextPage: false,
      isLoading: false,
      errorMessage: "Past Meets are temporarily unavailable.",
      retry,
    });

    renderPastMeets();

    expect(screen.getByRole("alert").textContent).toContain("Past Meets are temporarily unavailable.");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledOnce();
  });

  it("shows a placeholder when the Venue image URL is invalid", () => {
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "venue-main", date: "2026-03-20",
        selectedVenueSummary: { id: "venue-main", status: "active", name: "The Maypole", image: "invalid" },
      }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });

    renderPastMeets();

    expect(screen.getByText("No image available")).toBeTruthy();
    expect(screen.queryByAltText("Photo of The Maypole")).toBeNull();
  });

  it("falls back to placeholder when image request fails", () => {
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "venue-main", date: "2026-03-20",
        selectedVenueSummary: { id: "venue-main", status: "active", name: "The Maypole", image: "https://img.example.com/maypole.png" },
      }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });

    renderPastMeets();

    const image = screen.getByAltText("Photo of The Maypole");
    fireEvent.error(image);

    expect(screen.getByText("No image available")).toBeTruthy();
    expect(screen.queryByAltText("Photo of The Maypole")).toBeNull();
  });

  it("keeps a historical Meet visible when its Venue is confirmed missing", () => {
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "missing-venue", date: "2026-03-20",
        selectedVenueSummary: { id: "missing-venue", status: "missing", name: "" },
      }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });

    renderPastMeets();

    expect(screen.getByText("Venue unavailable")).toBeTruthy();
    expect(screen.getByText("2026-03-20")).toBeTruthy();
  });

  it("keeps a historical Meet visible when its Venue has been deleted", () => {
    usePastMeetNavigationMock.mockReturnValue({
      meetData: createPastPollData({
        selectedVenueId: "deleted-venue", date: "2026-03-20",
        selectedVenueSummary: { id: "deleted-venue", status: "deleted", name: "The Old Crown" },
      }),
      hasNextPage: false,
      isLoading: false,
      errorMessage: null,
      retry: vi.fn(),
    });

    renderPastMeets();

    expect(screen.getByText("The Old Crown")).toBeTruthy();
    expect(screen.getByText("2026-03-20")).toBeTruthy();
  });
});
