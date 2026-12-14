// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PollVote from "./PollVote";
import ActivePoll from "./ActivePoll";
import { removeVenueFromMeet } from "../../dbtools/polls";

const { showAttendanceMock, useSelectorMock, useAttendanceMock, useRoleMock, useUserPrivateDataMock, useVotesMock, changeVoteMock, retryVoteMock, onSnapshotMock, updateDocMock, setGlobalAttendanceMock, runTransactionMock } = vi.hoisted(() => ({
    showAttendanceMock: vi.fn(() => <div data-testid="show-attendance" />),
    useSelectorMock: vi.fn(),
    useAttendanceMock: vi.fn(),
    useRoleMock: vi.fn(),
    useUserPrivateDataMock: vi.fn(),
    useVotesMock: vi.fn(),
    changeVoteMock: vi.fn(async () => true),
    retryVoteMock: vi.fn(async () => true),
    onSnapshotMock: vi.fn(),
    updateDocMock: vi.fn(async () => undefined),
    setGlobalAttendanceMock: vi.fn(),
    runTransactionMock: vi.fn(async (_db, callback) => callback({
        get: vi.fn(async () => ({ exists: () => true })),
        set: vi.fn(async (ref, payload) => updateDocMock(ref, payload)),
    })),
}));

vi.mock("react-redux", () => ({
    useSelector: useSelectorMock,
}));

vi.mock("../../firebase", () => ({ db: {} }));

vi.mock("firebase/firestore", () => ({
    doc: (_db, collection, id) => `${collection}/${id}`,
    onSnapshot: onSnapshotMock,
    updateDoc: updateDocMock,
    arrayUnion: (value) => `arrayUnion:${value}`,
    arrayRemove: (value) => `arrayRemove:${value}`,
    runTransaction: runTransactionMock,
}));

vi.mock("../../hooks/useAttendance", () => ({
    default: useAttendanceMock,
}));

vi.mock("../../hooks/useVotes", () => ({
    default: useVotesMock,
}));

vi.mock("../../hooks/useRole", () => ({
    default: useRoleMock,
}));

vi.mock("../../hooks/useUserPrivateData", () => ({
    default: useUserPrivateDataMock,
}));

vi.mock("../../dbtools/polls", () => ({
    addVenueToMeet: vi.fn(),
    deleteMeet: vi.fn(),
    removeVenueFromMeet: vi.fn(async () => undefined),
}));

vi.mock("../../hooks/useOnlineStatus", () => ({ default: () => ({ isOnline: true }) }));
vi.mock("../../hooks/useAutopopulateVenueSelector", () => ({
    default: () => ({ mostVisited: [], leastVisited: [], random: [], isLoading: false }),
}));
vi.mock("../../hooks/useAutopopulateAction", () => ({ default: () => ({ handleAutopopulate: vi.fn() }) }));

vi.mock("./ShowAttendance", () => ({
    default: showAttendanceMock,
}));

vi.mock("./AttendanceActions", () => ({
    default: () => <div data-testid="attendance-actions" />,
}));

vi.mock("./ETAInput", () => ({
    default: () => <div data-testid="eta-input" />,
}));

vi.mock("./ConfirmModal", () => ({
    QuestionRender: ({ question }) => <button type="button">{question}</button>,
}));

vi.mock("./Button", () => ({
    default: ({ children, ...props }) => <button {...props}>{children}</button>,
}));

vi.mock("./VenueOptions", () => ({
    default: () => <div data-testid="venue-options" />,
}));

vi.mock("./VenueFilter", () => ({
    default: () => <div data-testid="venue-filter" />,
    antiVenueParams: {},
}));

vi.mock("./AutopopulateButton", () => ({
    default: () => <div data-testid="autopopulate-button" />,
}));

vi.mock("../pages/MeetChatModal", () => ({
    default: () => <div data-testid="event-chat-modal" />,
}));

vi.mock("./PollVote.module.css", () => ({
    default: new Proxy({}, { get: (_, key) => String(key) }),
}));

function renderPollVote(mobile, venues = {}) {
    return render(
        <PollVote
            poll_id="poll-1"
            poll_data={{
                date: "2026-05-11",
                venues: {
                    any: {},
                    "venue-1": { name: "Venue 1" },
                },
            }}
            venues={venues}
            on_complete={vi.fn()}
            mobile={mobile}
        />
    );
}

describe("PollVote attendance display mode", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        useSelectorMock.mockReturnValue("user-1");
        useVotesMock.mockReturnValue({
            optionsById: {
                any: { total: 0, anonymousCount: 0, voterUids: [] },
                "venue-1": { total: 0, anonymousCount: 0, voterUids: [] },
            },
            voterProfiles: {
                "user-1": { uid: "user-1", name: "Alice" },
                "user-2": { uid: "user-2", name: "Bob" },
            },
            selectedOptionIds: [],
            pendingOptionIds: [],
            retrySelections: {},
            changeVote: changeVoteMock,
            retryVote: retryVoteMock,
            errorMessage: "",
        });
        useAttendanceMock.mockReturnValue({
            attendance: {},
            setAttendanceStatus: vi.fn(),
            clearAttendance: vi.fn(),
            setAttendanceForMultipleVenues: vi.fn(),
            setGlobalAttendanceStatus: setGlobalAttendanceMock,
            setEta: vi.fn(),
            clearEta: vi.fn(),
            attendanceProfiles: {},
            isLoading: false,
            errorMessage: "",
        });
        useRoleMock.mockImplementation((roleName) => roleName === "canShowVoters" || roleName === "canVote");
        useUserPrivateDataMock.mockReturnValue(null);
    });

    afterEach(() => {
        cleanup();
    });

    it("shows voting and attendance in separate columns", () => {
        renderPollVote(false);

        expect(screen.getByRole("columnheader", { name: "Venue" })).toBeTruthy();
        expect(screen.getByRole("columnheader", { name: "Votes" })).toBeTruthy();
        expect(screen.getByRole("columnheader", { name: "Attendance" })).toBeTruthy();
        expect(screen.getByLabelText("Attendance for Venue 1")).toBeTruthy();
        expect(showAttendanceMock).not.toHaveBeenCalled();
    });

    it("does not show attendance details when only votes are present", () => {
        useVotesMock.mockReturnValue({
            optionsById: {
                any: { total: 1, anonymousCount: 0, voterUids: ["user-1"] },
                "venue-1": { total: 1, anonymousCount: 0, voterUids: ["user-1"] },
            },
            voterProfiles: { "user-1": { uid: "user-1", name: "Alice" } },
            selectedOptionIds: ["any", "venue-1"],
            pendingOptionIds: [],
            retrySelections: {},
            changeVote: changeVoteMock,
            retryVote: retryVoteMock,
            errorMessage: "",
        });
        renderPollVote(true);

        expect(screen.queryByRole("button", { name: /view attendance/i })).toBeNull();
        expect(showAttendanceMock).not.toHaveBeenCalled();
    });

    it("renders the Meet's venue choices in the voting table", () => {
        renderPollVote(false);

        expect(screen.getByText("Venue 1")).toBeTruthy();
        expect(screen.getByText("Any venue")).toBeTruthy();
    });

    it("keeps Any-Venue attendance off restaurant voting rows but shows explicit responses", () => {
        const venue = { "venue-1": { name: "Bistro 12", venueType: "restaurant" } };
        useAttendanceMock.mockReturnValue({
            attendance: { any: { canCome: ["user-1"], cannotCome: [] } },
            setAttendanceStatus: vi.fn(),
            clearAttendance: vi.fn(),
            setAttendanceForMultipleVenues: vi.fn(),
            setGlobalAttendanceStatus: setGlobalAttendanceMock,
            setEta: vi.fn(),
            clearEta: vi.fn(),
            attendanceProfiles: {},
            isLoading: false,
            errorMessage: "",
        });
        const { rerender } = renderPollVote(false, venue);
        const restaurantRow = screen.getByText("Bistro 12").closest("tr");
        expect(within(restaurantRow).getByRole("button", { name: "Going" }).getAttribute("aria-pressed")).toBe("false");

        useAttendanceMock.mockReturnValue({
            attendance: {
                any: { canCome: ["user-1"], cannotCome: [] },
                "venue-1": { canCome: ["user-1"], cannotCome: [] },
            },
            setAttendanceStatus: vi.fn(),
            clearAttendance: vi.fn(),
            setAttendanceForMultipleVenues: vi.fn(),
            setGlobalAttendanceStatus: setGlobalAttendanceMock,
            setEta: vi.fn(),
            clearEta: vi.fn(),
            attendanceProfiles: {},
            isLoading: false,
            errorMessage: "",
        });
        rerender(
            <PollVote
                poll_id="poll-1"
                poll_data={{ date: "2026-05-11", venues: { any: {}, "venue-1": { name: "Venue 1" } } }}
                venues={venue}
                on_complete={vi.fn()}
                mobile={false}
            />
        );

        expect(within(screen.getByText("Bistro 12").closest("tr")).getByRole("button", { name: "Going" }).getAttribute("aria-pressed")).toBe("true");
    });

    it("lets members withdraw their standing attendance response", async () => {
        const clearAttendanceMock = vi.fn();
        useAttendanceMock.mockReturnValue({
            attendance: { any: { canCome: ["user-1"], cannotCome: [] } },
            setAttendanceStatus: vi.fn(),
            clearAttendance: clearAttendanceMock,
            setAttendanceForMultipleVenues: vi.fn(),
            setGlobalAttendanceStatus: setGlobalAttendanceMock,
            setEta: vi.fn(),
            clearEta: vi.fn(),
            attendanceProfiles: {},
            isLoading: false,
            errorMessage: "",
        });
        renderPollVote(false);

        const globalRow = screen.getByText("Any venue").closest("tr");
        fireEvent.click(within(globalRow).getByRole("button", { name: "Going" }));
        await waitFor(() => expect(clearAttendanceMock).toHaveBeenCalledWith("any"));
    });

    it("renders a streamed candidate using its catalogue name", () => {
        const { rerender } = render(<ActivePoll
            poll_id="poll-1"
            poll_data={{ date: "2026-05-11", venues: { "venue-1": true } }}
            venues={{}}
            on_complete={vi.fn()}
        />);

        expect(within(screen.getByRole("table")).getByText("Unknown venue")).toBeTruthy();
        rerender(<ActivePoll
            poll_id="poll-1"
            poll_data={{ date: "2026-05-11", venues: { "venue-1": true } }}
            venues={{ "venue-1": { name: "Venue 1" } }}
            on_complete={vi.fn()}
        />);

        expect(within(screen.getByRole("table")).getByText("Venue 1")).toBeTruthy();
    });

    it("votes for a Meet venue", async () => {
        renderPollVote(false);
        const row = screen.getByText("Venue 1").closest("tr");
        fireEvent.click(within(row).getByRole("button", { name: "Vote for Venue 1" }));
        await waitFor(() => expect(changeVoteMock).toHaveBeenCalledWith("venue-1", true));
    });

    it("keeps the any option independently selectable", async () => {
        renderPollVote(false);
        const row = screen.getByText("Any venue").closest("tr");
        fireEvent.click(within(row).getByRole("button", { name: "Vote for any venue" }));

        await waitFor(() => expect(changeVoteMock).toHaveBeenCalledWith("any", true));
    });

    it("shows a disabled pending state while a vote is being saved", () => {
        useVotesMock.mockReturnValue({
            optionsById: { "venue-1": { total: 0, anonymousCount: 0, voterUids: [] } },
            voterProfiles: {},
            selectedOptionIds: [],
            pendingOptionIds: ["venue-1"],
            retrySelections: {},
            changeVote: changeVoteMock,
            retryVote: retryVoteMock,
            errorMessage: "",
        });
        renderPollVote(false);
        const row = screen.getByText("Venue 1").closest("tr");
        expect(within(row).getByRole("button", { name: "Vote for Venue 1" }).disabled).toBe(true);
    });

    it("lets voters withdraw a preserved vote for a removed option", async () => {
        useVotesMock.mockReturnValue({
            optionsById: { "venue-1": { total: 0, anonymousCount: 0, voterUids: [] } },
            voterProfiles: {},
            selectedOptionIds: ["removed-venue"],
            pendingOptionIds: [],
            retrySelections: {},
            changeVote: changeVoteMock,
            retryVote: retryVoteMock,
            errorMessage: "",
        });
        renderPollVote(false);

        fireEvent.click(screen.getByRole("button", { name: "Withdraw vote for removed-venue (removed)" }));

        await waitFor(() => expect(changeVoteMock).toHaveBeenCalledWith("removed-venue", false));
    });

    it("keeps a removed-option withdrawal available for retry", async () => {
        useVotesMock.mockReturnValue({
            optionsById: { "venue-1": { total: 0, anonymousCount: 0, voterUids: [] } },
            voterProfiles: {},
            selectedOptionIds: [],
            pendingOptionIds: [],
            retrySelections: { "removed-venue": false },
            changeVote: changeVoteMock,
            retryVote: retryVoteMock,
            errorMessage: "Your vote could not be confirmed.",
        });
        renderPollVote(false);

        fireEvent.click(screen.getByRole("button", { name: "Retry withdrawal for a removed option" }));

        await waitFor(() => expect(retryVoteMock).toHaveBeenCalledWith("removed-venue"));
        expect(screen.getByRole("status").textContent).toContain("Your vote could not be confirmed.");
    });

    it("removes a Meet venue when permitted", async () => {
        useRoleMock.mockImplementation((roleName) => roleName === "canAddPubToPoll");
        render(<ActivePoll poll_id="poll-1" poll_data={{ date: "2026-05-11", venues: { "venue-1": true } }} venues={{ "venue-1": { name: "Venue 1" } }} on_complete={vi.fn()} />);
        fireEvent.click(screen.getByRole("tab", { name: "Edit venues" }));
        fireEvent.click(screen.getByRole("button", { name: "Remove Venue 1" }));

        await waitFor(() => expect(removeVenueFromMeet).toHaveBeenCalledWith("poll-1", "venue-1"));
    });

    it("sets attendance for every Meet venue", async () => {
        renderPollVote(false);
        const row = screen.getByText("Any venue").closest("tr");
        fireEvent.click(within(row).getByRole("button", { name: "Going" }));
        await waitFor(() => expect(setGlobalAttendanceMock).toHaveBeenCalledWith("canCome"));
    });
});
