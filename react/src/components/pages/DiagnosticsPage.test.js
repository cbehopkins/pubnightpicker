// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const {
    collectionMock,
    docMock,
    getDocMock,
    limitMock,
    onSnapshotMock,
    orderByMock,
    queryMock,
    whereMock,
    timestampFromDateMock,
} = vi.hoisted(() => ({
    collectionMock: vi.fn(() => "collection-ref"),
    docMock: vi.fn((_db, collectionName, id) => `${collectionName}/${id}`),
    getDocMock: vi.fn(),
    limitMock: vi.fn((n) => ({ type: "limit", n })),
    onSnapshotMock: vi.fn(),
    orderByMock: vi.fn((field, direction) => ({ type: "orderBy", field, direction })),
    queryMock: vi.fn(() => "query-ref"),
    whereMock: vi.fn((field, op, value) => ({ type: "where", field, op, value })),
    timestampFromDateMock: vi.fn((date) => ({ fromDate: date })),
}));

const {
    useOpenMeetsMock,
} = vi.hoisted(() => ({
    useOpenMeetsMock: vi.fn(),
}));
const { previewCandidatePoolsMock } = vi.hoisted(() => ({ previewCandidatePoolsMock: vi.fn() }));

vi.mock("firebase/firestore", () => ({
    Timestamp: {
        fromDate: timestampFromDateMock,
    },
    collection: collectionMock,
    doc: docMock,
    getDoc: getDocMock,
    limit: limitMock,
    onSnapshot: onSnapshotMock,
    orderBy: orderByMock,
    query: queryMock,
    where: whereMock,
}));

vi.mock("../../firebase", () => ({
    db: {},
}));

vi.mock("react-redux", () => ({
    useSelector: (select) => select({ auth: { uid: "admin-user" }, group: { groupId: "group-1" } }),
}));

vi.mock("../ProtectedRoute", () => ({
    default: (Component) => Component,
}));

vi.mock("../UI/BackendPingPanel", () => ({
    default: () => <section aria-label="Last Orders API">Last Orders API</section>,
}));

vi.mock("../UI/NotificationPingPanel", () => ({
    default: ({ title, buttonLabel }) => (
        <section aria-label={title}>
            <h2>{title}</h2>
            <button type="button">{buttonLabel}</button>
        </section>
    ),
}));

vi.mock("../../hooks/useMeets", () => ({
    useOpenMeets: useOpenMeetsMock,
}));

vi.mock("../../dbtools/polls", () => ({
    previewMeetCandidatePools: previewCandidatePoolsMock,
}));

const { fetchPublicProfileMock } = vi.hoisted(() => ({ fetchPublicProfileMock: vi.fn() }));

vi.mock("../../utils/publicProfiles", () => ({
    fetchPublicProfile: fetchPublicProfileMock,
}));

const { watchSilenceMock, setSilenceMock } = vi.hoisted(() => ({ watchSilenceMock: vi.fn(() => () => { }), setSilenceMock: vi.fn() }));
const { watchAdminDeleteMock, setAdminDeleteMock } = vi.hoisted(() => ({
    watchAdminDeleteMock: vi.fn(() => () => { }), setAdminDeleteMock: vi.fn(),
}));

vi.mock("../../dbtools/diagnosticsConfig", () => ({
    DEFAULT_NOTIFICATION_SETTINGS: { SilenceNotifications: false, NotifyPollActorWhenSilenced: false, KeepChatNotificationsWhenSilenced: false },
    watchNotificationSettings: watchSilenceMock,
    setNotificationSetting: setSilenceMock,
    watchAdminDeletePaused: watchAdminDeleteMock,
    setAdminDeletePaused: setAdminDeleteMock,
}));

import DiagnosticsPage, { AdminConfigPage, AdminLogsPage, AdminDeletePanel, AutopopulateCandidateListsPanel, EmailSuppressionPanel, PollActionAuditPanel } from "./DiagnosticsPage";

describe("AdminDeletePanel", () => {
    const checkbox = () => screen.getByRole("checkbox", { name: "Pause admin deletions" });
    beforeEach(() => {
        watchAdminDeleteMock.mockReset();
        watchAdminDeleteMock.mockImplementation((onValue) => { onValue(false); return () => { }; });
        setAdminDeleteMock.mockReset();
        setAdminDeleteMock.mockResolvedValue(undefined);
    });
    afterEach(() => cleanup());

    it("disables the control while loading and unsubscribes on unmount", () => {
        const unsubscribe = vi.fn();
        watchAdminDeleteMock.mockImplementation(() => unsubscribe);
        const { unmount } = render(<AdminDeletePanel />);
        expect(checkbox()).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("Loading");
        unmount();
        expect(unsubscribe).toHaveBeenCalledOnce();
    });

    it("writes both directions and reflects confirmed updates", async () => {
        let deliver;
        watchAdminDeleteMock.mockImplementation((onValue) => { deliver = onValue; onValue(false); return () => { }; });
        render(<AdminDeletePanel />);
        expect(checkbox()).not.toBeChecked();
        fireEvent.click(checkbox());
        await waitFor(() => expect(setAdminDeleteMock).toHaveBeenCalledWith(true));
        expect(checkbox()).not.toBeChecked();
        await waitFor(() => expect(checkbox()).not.toBeDisabled());
        act(() => deliver(true));
        expect(checkbox()).toBeChecked();
        expect(screen.getByRole("status")).toHaveTextContent("processing paused");
        fireEvent.click(checkbox());
        await waitFor(() => expect(setAdminDeleteMock).toHaveBeenLastCalledWith(false));
        act(() => deliver(false));
        await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("processing enabled"));
    });

    it("disables the checkbox while saving", async () => {
        let finish;
        setAdminDeleteMock.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
        render(<AdminDeletePanel />);
        fireEvent.click(checkbox());
        expect(checkbox()).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("Saving");
        await act(async () => finish());
        expect(checkbox()).not.toBeDisabled();
    });

    it("reports write failures without changing the stored state", async () => {
        watchAdminDeleteMock.mockImplementation((onValue) => { onValue(true); return () => { }; });
        setAdminDeleteMock.mockRejectedValue(new Error("Write denied"));
        render(<AdminDeletePanel />);
        fireEvent.click(checkbox());
        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Write denied"));
        expect(checkbox()).toBeChecked();
    });

    it("reports read or initialization errors instead of presenting an enabled service", () => {
        watchAdminDeleteMock.mockImplementation((_onValue, onError) => { onError(new Error("Initialization denied")); return () => { }; });
        render(<AdminDeletePanel />);
        expect(checkbox()).toBeDisabled();
        expect(screen.getByRole("alert")).toHaveTextContent("Initialization denied");
        expect(screen.getByRole("status")).toHaveTextContent("unavailable");
    });
});

describe("EmailSuppressionPanel", () => {
    const defaults = { SilenceNotifications: false, NotifyPollActorWhenSilenced: false, KeepChatNotificationsWhenSilenced: false };
    const mainCheckbox = () => screen.getByRole("checkbox", { name: "Silence notifications" });
    beforeEach(() => {
        watchSilenceMock.mockReset();
        watchSilenceMock.mockImplementation((onValue) => { onValue(defaults); return () => { }; });
        setSilenceMock.mockReset();
        setSilenceMock.mockResolvedValue(undefined);
    });
    afterEach(() => cleanup());

    it("shows loading and cleans up its subscription", () => {
        const unsubscribe = vi.fn();
        watchSilenceMock.mockImplementation(() => unsubscribe);
        const { unmount } = render(<EmailSuppressionPanel />);
        expect(mainCheckbox()).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("Loading");
        unmount();
        expect(unsubscribe).toHaveBeenCalledOnce();
    });

    it("writes both directions and follows subscription changes", async () => {
        let deliver;
        watchSilenceMock.mockImplementation((onValue) => { deliver = onValue; onValue(defaults); return () => { }; });
        render(<EmailSuppressionPanel />);
        fireEvent.click(mainCheckbox());
        await waitFor(() => expect(setSilenceMock).toHaveBeenCalledWith("SilenceNotifications", true));
        expect(mainCheckbox()).toBeChecked();
        expect(mainCheckbox()).toBeDisabled();
        act(() => deliver({ ...defaults, SilenceNotifications: true }));
        await waitFor(() => expect(mainCheckbox()).not.toBeDisabled());
        expect(mainCheckbox()).toBeChecked();
        expect(screen.getByRole("status")).toHaveTextContent("Test notifications remain silenced");
        expect(screen.getByRole("checkbox", { name: "Silence notifications" })).toBeChecked();
        expect(screen.getByText("Test notification acknowledgements confirm handling, not live delivery.")).toBeTruthy();
        fireEvent.click(mainCheckbox());
        await waitFor(() => expect(setSilenceMock).toHaveBeenLastCalledWith("SilenceNotifications", false));
    });

    it("keeps the clicked value until the subscription confirms the write", async () => {
        let deliver;
        let finish;
        watchSilenceMock.mockImplementation((onValue) => { deliver = onValue; onValue(defaults); return () => { }; });
        setSilenceMock.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
        render(<EmailSuppressionPanel />);
        fireEvent.click(mainCheckbox());
        expect(mainCheckbox()).toBeChecked();
        expect(mainCheckbox()).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("Saving");
        act(() => deliver(defaults));
        expect(mainCheckbox()).toBeChecked();
        await act(async () => finish());
        expect(mainCheckbox()).toBeChecked();
        expect(mainCheckbox()).toBeDisabled();
        act(() => deliver({ ...defaults, SilenceNotifications: true }));
        expect(mainCheckbox()).toBeChecked();
        expect(mainCheckbox()).not.toBeDisabled();
    });

    it("reports failed writes without changing the database-backed checkbox", async () => {
        setSilenceMock.mockRejectedValue(new Error("Write denied"));
        render(<EmailSuppressionPanel />);
        fireEvent.click(mainCheckbox());
        await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Write denied"));
        expect(mainCheckbox()).not.toBeChecked();
    });

    it("does not present a read error as notifications enabled", () => {
        watchSilenceMock.mockImplementation((_onValue, onError) => { onError(new Error("Read denied")); return () => { }; });
        render(<EmailSuppressionPanel />);
        expect(mainCheckbox()).toBeDisabled();
        expect(screen.getByRole("status")).toHaveTextContent("unavailable");
        expect(screen.getByRole("alert")).toHaveTextContent("Read denied");
    });

    it("retains dormant exceptions and writes each flag independently", async () => {
        let deliver;
        watchSilenceMock.mockImplementation((onValue) => { deliver = onValue; onValue({ ...defaults, NotifyPollActorWhenSilenced: true }); return () => { }; });
        render(<EmailSuppressionPanel />);
        const actor = screen.getByRole("checkbox", { name: "Notify poll actor while silenced" });
        const chat = screen.getByRole("checkbox", { name: "Keep chat notifications while silenced" });
        expect(actor).toBeChecked();
        expect(actor).toBeDisabled();
        expect(chat).toBeDisabled();
        act(() => deliver({ ...defaults, SilenceNotifications: true, NotifyPollActorWhenSilenced: true }));
        fireEvent.click(chat);
        await waitFor(() => expect(setSilenceMock).toHaveBeenCalledWith("KeepChatNotificationsWhenSilenced", true));
        expect(chat).toBeChecked();
        act(() => deliver({ ...defaults, SilenceNotifications: true, NotifyPollActorWhenSilenced: true, KeepChatNotificationsWhenSilenced: true }));
        await waitFor(() => expect(chat).not.toBeDisabled());
        fireEvent.click(actor);
        await waitFor(() => expect(setSilenceMock).toHaveBeenCalledWith("NotifyPollActorWhenSilenced", false));
    });
});

it("keeps Last Orders and push diagnostics without the manual notification-tool ping", () => {
    onSnapshotMock.mockImplementation(() => () => { });
    render(<DiagnosticsPage />);
    expect(screen.getByRole("region", { name: "Last Orders API" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Push Diagnostics" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send Push To Me" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ping Notification Tool" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Admin Deletions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Poll Action Audit" })).not.toBeInTheDocument();
    cleanup();
});

it("keeps runtime controls on Config", () => {
    render(<AdminConfigPage />);
    expect(screen.getByRole("region", { name: "Admin Deletions" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Silence notifications" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Last Orders API" })).not.toBeInTheDocument();
    cleanup();
});

it("keeps the poll action audit on Logs", () => {
    onSnapshotMock.mockImplementation(() => () => { });
    render(<AdminLogsPage />);
    expect(screen.getByRole("heading", { name: "Poll Action Audit" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Silence notifications" })).not.toBeInTheDocument();
    cleanup();
});

describe("AutopopulateCandidateListsPanel", () => {
    beforeEach(() => {
        useOpenMeetsMock.mockReturnValue({
            isLoading: false, isStale: false, errorMessage: null,
            sortedByDate: () => [
                ["meet-1", { date: "2026-06-10", venues: { "venue-1": true } }],
            ],
        });
        previewCandidatePoolsMock.mockResolvedValue({
            most_visited: [{ id: "venue-2", name: "The Oak", count: 4, last_won_date: "2026-05-01" }],
            least_visited: [{ id: "venue-3", name: "The Crown", count: 1, last_won_date: "2026-02-14" }],
            general: [{ id: "venue-4", name: "The Bell", count: 2 }],
        });
    });

    afterEach(() => {
        cleanup();
    });

    it("loads on demand and can be hidden again", async () => {
        render(<AutopopulateCandidateListsPanel />);

        expect(screen.getByText("Autopopulate Candidate Lists")).toBeTruthy();
        expect(screen.getByRole("button", { name: "Load Candidate Lists" })).toBeTruthy();
        expect(useOpenMeetsMock).not.toHaveBeenCalled();
        expect(previewCandidatePoolsMock).not.toHaveBeenCalled();

        fireEvent.click(screen.getByRole("button", { name: "Load Candidate Lists" }));

        await waitFor(() => expect(previewCandidatePoolsMock).toHaveBeenCalledWith("meet-1"));
        expect(await screen.findByText("Most visited")).toBeTruthy();
        expect(screen.getByText("Least visited")).toBeTruthy();
        expect(screen.getByText("Random viable")).toBeTruthy();
        expect(screen.getByText(/The Oak/)).toBeTruthy();
        expect(screen.getByText(/The Crown/)).toBeTruthy();
        expect(screen.getByText(/The Bell/)).toBeTruthy();

        fireEvent.click(screen.getByRole("button", { name: "Hide Candidate Lists" }));

        expect(screen.queryByText("Most visited")).toBeNull();
        expect(screen.queryByText("Least visited")).toBeNull();
        expect(screen.queryByText("Random viable")).toBeNull();
        expect(screen.getByRole("button", { name: "Load Candidate Lists" })).toBeTruthy();
    });
});

describe("PollActionAuditPanel", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        fetchPublicProfileMock.mockImplementation(async (uid) => {
            if (uid === "user-a") {
                return { name: "Alex" };
            }
            return {};
        });
        onSnapshotMock.mockImplementation((_q, onNext) => {
            onNext({
                docs: [
                    {
                        id: "a1",
                        data: () => ({
                            at: { toDate: () => new Date("2026-05-15T12:00:00.000Z") },
                            actionType: "create",
                            pollId: "poll-1",
                            pollDate: "2026-05-16",
                            actorUid: "user-a",
                        }),
                    },
                    {
                        id: "a2",
                        data: () => ({
                            at: { toDate: () => new Date("2026-05-15T12:01:00.000Z") },
                            actionType: "addVenue",
                            pollId: "poll-1",
                            pollDate: "2026-05-16",
                            actorUid: "user-a",
                            selectedVenueId: "venue-1",
                            venueName: "The Anchor",
                        }),
                    },
                    {
                        id: "a3",
                        data: () => ({
                            at: { toDate: () => new Date("2026-05-15T12:02:00.000Z") },
                            actionType: "complete",
                            pollId: "poll-auto",
                            pollDate: "2026-05-16",
                            actorUid: "backend:auto",
                            selectedVenueId: "event-1",
                        }),
                    },
                ],
            });
            return () => undefined;
        });
    });

    afterEach(() => {
        cleanup();
    });

    it("renders audit rows and filters by selected action", async () => {
        render(<PollActionAuditPanel />);

        expect(screen.getByText("Poll Action Audit")).toBeTruthy();
        expect(screen.getByText("create")).toBeTruthy();
        expect(screen.getByText("addVenue")).toBeTruthy();
        expect(screen.getByText("complete")).toBeTruthy();
        expect(screen.getByText(/venue=venue-1 \(The Anchor\)/)).toBeTruthy();
        expect(screen.getByText("Backend (automatic)")).toBeTruthy();
        expect(screen.getByRole("option", { name: "Last 10 entries" })).toBeTruthy();
        expect(screen.getByRole("option", { name: "Last 50 entries" })).toBeTruthy();
        expect(screen.getByRole("option", { name: "Last 100 entries" })).toBeTruthy();

        await waitFor(() => {
            expect(screen.getAllByText("Alex").length).toBeGreaterThan(0);
        });
        expect(fetchPublicProfileMock).toHaveBeenCalledTimes(1);
        expect(fetchPublicProfileMock).toHaveBeenCalledWith("user-a");
        expect(screen.getAllByText("user-a").length).toBeGreaterThan(0);

        fireEvent.change(screen.getByLabelText("Action"), { target: { value: "addVenue" } });

        expect(screen.queryByText("create")).toBeNull();
        expect(screen.getByText("addVenue")).toBeTruthy();
        expect(screen.getByText("Showing venue add events")).toBeTruthy();
    });
});
