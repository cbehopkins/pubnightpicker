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
const { previewCandidatePoolsMock, fetchOpenMeetsMock } = vi.hoisted(() => ({
    previewCandidatePoolsMock: vi.fn(),
    fetchOpenMeetsMock: vi.fn(),
}));
const { streamLastOrdersMock } = vi.hoisted(() => ({ streamLastOrdersMock: vi.fn() }));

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

vi.mock("../../utils/lastOrdersApi", () => ({
    streamLastOrders: streamLastOrdersMock,
    LastOrdersApiError: class LastOrdersApiError extends Error {
        constructor(code, message, options = {}) {
            super(message);
            this.code = code;
            this.status = options.status;
        }
    },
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

vi.mock("../UI/PushDiagnosticPanel", () => ({
    default: () => (
        <section aria-label="Push Diagnostics">
            <h2>Push Diagnostics</h2>
            <button type="button">Send Push To Me</button>
        </section>
    ),
}));

vi.mock("../../hooks/useMeets", () => ({
    useOpenMeets: useOpenMeetsMock,
}));

vi.mock("../../dbtools/polls", () => ({
    fetchOpenMeets: fetchOpenMeetsMock,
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
import { LastOrdersApiError } from "../../utils/lastOrdersApi";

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
    expect(screen.queryByRole("heading", { name: "Meet Action Audit" })).not.toBeInTheDocument();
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
    streamLastOrdersMock.mockResolvedValue(undefined);
    render(<AdminLogsPage />);
    expect(screen.getByRole("heading", { name: "Meet Action Audit" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Silence notifications" })).not.toBeInTheDocument();
    cleanup();
});

it("shows Venue and Location changes in Admin Logs", async () => {
    streamLastOrdersMock.mockImplementation((path, options) => {
        options.onopen({ ok: true, headers: { get: () => "text/event-stream" } });
        if (path === "/api/admin/catalogue-action-audit/stream") {
            options.onmessage({
                event: "catalogue_action_audit", data: JSON.stringify({
                    entries: [{
                        id: "audit-1", at: "2026-12-23T12:00:00Z", action_type: "update",
                        resource_type: "venue", resource_id: "venue-1", resource_name: "The Anchor",
                        actor_uid: "user-a", changed_fields: ["location_id"],
                    }]
                })
            });
        }
        return new Promise(() => { });
    });
    render(<AdminLogsPage />);
    expect(await screen.findByText("The Anchor")).toBeInTheDocument();
    expect(screen.getByText("location_id")).toBeInTheDocument();
    expect(screen.getByText("user-a")).toBeInTheDocument();
    cleanup();
});

it("reports a signed-out catalogue audit stream", async () => {
    streamLastOrdersMock.mockImplementation((path) => {
        if (path === "/api/admin/catalogue-action-audit/stream") throw new LastOrdersApiError("signed_out", "Sign in required");
        return new Promise(() => { });
    });
    render(<AdminLogsPage />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Venue and Location audit records are unavailable");
    cleanup();
});

describe("AutopopulateCandidateListsPanel", () => {
    beforeEach(() => {
        fetchOpenMeetsMock.mockReset();
        previewCandidatePoolsMock.mockReset();
        useOpenMeetsMock.mockReset();
        fetchOpenMeetsMock.mockResolvedValue([
            ["meet-1", { date: "2026-06-10", venues: { "venue-1": true } }],
        ]);
        previewCandidatePoolsMock.mockResolvedValue({
            most_visited: [{ id: "venue-2", name: "The Oak", count: 4, last_won_date: "2026-05-01" }],
            least_visited: [{ id: "venue-3", name: "The Crown", count: 1, last_won_date: "2026-02-14" }],
            general: [{ id: "venue-4", name: "The Bell", count: 2 }],
        });
    });

    afterEach(() => {
        cleanup();
    });

    it("loads and refreshes Meets and previews without opening the Open Meets stream", async () => {
        render(<AutopopulateCandidateListsPanel />);

        expect(screen.getByText("Autopopulate Candidate Lists")).toBeTruthy();
        expect(screen.getByRole("button", { name: "Load Candidate Lists" })).toBeTruthy();
        expect(fetchOpenMeetsMock).not.toHaveBeenCalled();
        expect(useOpenMeetsMock).not.toHaveBeenCalled();
        expect(previewCandidatePoolsMock).not.toHaveBeenCalled();

        fireEvent.click(screen.getByRole("button", { name: "Load Candidate Lists" }));

        await waitFor(() => expect(fetchOpenMeetsMock).toHaveBeenCalledWith("group-1", expect.any(AbortSignal)));
        await waitFor(() => expect(previewCandidatePoolsMock).toHaveBeenCalledWith("meet-1", expect.any(AbortSignal)));
        expect(await screen.findByText("Most visited")).toBeTruthy();
        expect(screen.getByText(/The Oak/)).toBeTruthy();

        fireEvent.click(screen.getByRole("button", { name: "Refresh Candidate Lists" }));
        await waitFor(() => expect(fetchOpenMeetsMock).toHaveBeenCalledTimes(2));
        await waitFor(() => expect(previewCandidatePoolsMock).toHaveBeenCalledTimes(2));
        expect(useOpenMeetsMock).not.toHaveBeenCalled();

        fireEvent.click(screen.getByRole("button", { name: "Hide Candidate Lists" }));
        expect(screen.queryByText("Most visited")).toBeNull();
        expect(screen.getByRole("button", { name: "Load Candidate Lists" })).toBeTruthy();
    });

    it("uses Meet terminology when no active Meets are found", async () => {
        fetchOpenMeetsMock.mockResolvedValue([]);

        render(<AutopopulateCandidateListsPanel />);
        fireEvent.click(screen.getByRole("button", { name: "Load Candidate Lists" }));

        expect(await screen.findByText("No active Meets found.")).toBeTruthy();
        expect(screen.queryByText("No active polls found.")).toBeNull();
    });

    it("ignores stale refresh responses and shows retryable failures", async () => {
        let resolveFirst;
        let resolveSecond;
        fetchOpenMeetsMock
            .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve; }))
            .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve; }));

        render(<AutopopulateCandidateListsPanel />);
        fireEvent.click(screen.getByRole("button", { name: "Load Candidate Lists" }));
        fireEvent.click(await screen.findByRole("button", { name: "Refresh Candidate Lists" }));

        await act(async () => resolveSecond([["meet-2", { date: "2026-06-12" }]]));
        expect(await screen.findByText("meetId=meet-2")).toBeTruthy();
        await act(async () => resolveFirst([["meet-1", { date: "2026-06-10" }]]));
        expect(screen.queryByText("meetId=meet-1")).toBeNull();
        expect(screen.getByText("meetId=meet-2")).toBeTruthy();

        fetchOpenMeetsMock.mockRejectedValueOnce(new Error("Open Meets unavailable"));
        fireEvent.click(screen.getByRole("button", { name: "Refresh Candidate Lists" }));
        expect(await screen.findByRole("button", { name: "Retry" })).toBeTruthy();
        expect(screen.getByRole("alert")).toHaveTextContent("Open Meets unavailable");
    });
});

describe("PollActionAuditPanel", () => {
    beforeEach(() => {
        vi.clearAllMocks();
        streamLastOrdersMock.mockResolvedValue(undefined);
        fetchPublicProfileMock.mockImplementation(async (uid) => {
            if (uid === "user-a") {
                return { name: "Alex" };
            }
            return {};
        });
        streamLastOrdersMock.mockImplementation((_path, options) => {
            options.onopen({ ok: true, headers: { get: () => "text/event-stream" } });
            options.onmessage({
                event: "meet_action_audit",
                data: JSON.stringify({
                    entries: [
                        {
                            id: "a1",
                            at: "2026-05-15T12:00:00.000Z",
                            action_type: "create",
                            meet_id: "meet-1",
                            meet_date: "2026-05-16",
                            actor_uid: "user-a",
                        },
                        {
                            id: "a2",
                            at: "2026-05-15T12:01:00.000Z",
                            action_type: "addVenue",
                            meet_id: "meet-1",
                            meet_date: "2026-05-16",
                            actor_uid: "user-a",
                            selected_venue_id: "venue-1",
                            venue_name: "The Anchor",
                        },
                        {
                            id: "a3",
                            at: "2026-05-15T12:02:00.000Z",
                            action_type: "complete",
                            meet_id: "meet-auto",
                            meet_date: "2026-05-16",
                            actor_uid: "backend:auto",
                            selected_venue_id: "event-1",
                        },
                    ],
                }),
            });
            return new Promise((resolve) => options.signal.addEventListener("abort", resolve, { once: true }));
        });
    });

    afterEach(() => {
        cleanup();
    });

    it("loads audit snapshots from the authenticated Last Orders stream", () => {
        render(<PollActionAuditPanel />);

        expect(streamLastOrdersMock).toHaveBeenCalledWith(
            "/api/admin/meet-action-audit/stream",
            expect.objectContaining({ query: { window: "days:7" } }),
        );
        expect(onSnapshotMock).not.toHaveBeenCalled();
        fireEvent.change(screen.getByLabelText("Window"), { target: { value: "entries:10" } });
        expect(streamLastOrdersMock).toHaveBeenLastCalledWith(
            "/api/admin/meet-action-audit/stream",
            expect.objectContaining({ query: { window: "entries:10" } }),
        );
    });

    it("shows loading until the first server snapshot arrives", () => {
        streamLastOrdersMock.mockImplementation(() => new Promise(() => { }));
        render(<PollActionAuditPanel />);

        expect(screen.getByText("Loading audit records...")).toBeTruthy();
    });

    it("renders an empty state for an empty server snapshot", () => {
        streamLastOrdersMock.mockImplementation((_path, options) => {
            options.onopen({ ok: true, headers: { get: () => "text/event-stream" } });
            options.onmessage({ event: "meet_action_audit", data: JSON.stringify({ entries: [] }) });
            return new Promise(() => { });
        });
        render(<PollActionAuditPanel />);

        expect(screen.getByText("No matching Meet audit records found.")).toBeTruthy();
        expect(screen.getByRole("status")).toHaveTextContent("Live updates connected.");
    });

    it("keeps the last snapshot while reconnecting and replaces it on recovery", async () => {
        let streamOptions;
        streamLastOrdersMock.mockImplementation((_path, options) => {
            streamOptions = options;
            options.onopen({ ok: true, headers: { get: () => "text/event-stream" } });
            options.onmessage({
                event: "meet_action_audit",
                data: JSON.stringify({
                    entries: [{
                        id: "live-1",
                        at: "2026-05-15T12:00:00.000Z",
                        action_type: "create",
                        meet_id: "meet-1",
                        meet_date: "2026-05-16",
                        actor_uid: "user-a",
                    }]
                }),
            });
            return new Promise(() => { });
        });
        render(<PollActionAuditPanel />);

        await act(async () => streamOptions.onerror(new Error("connection interrupted")));
        expect(screen.getByRole("status")).toHaveTextContent("showing the last available records");
        expect(screen.getByText("create")).toBeTruthy();

        await act(async () => streamOptions.onmessage({ event: "meet_action_audit", data: JSON.stringify({ entries: [] }) }));
        expect(screen.getByText("No matching Meet audit records found.")).toBeTruthy();
        expect(screen.getByRole("status")).toHaveTextContent("Live updates connected.");
    });

    it("shows fatal authorization errors with a retry action", async () => {
        streamLastOrdersMock.mockImplementation((_path, options) =>
            Promise.resolve().then(() => options.onerror(new LastOrdersApiError("forbidden", "Global administrator authority is required."))),
        );
        render(<PollActionAuditPanel />);

        expect(await screen.findByRole("alert")).toHaveTextContent("Global administrator authority is required.");
        expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
        fireEvent.click(screen.getByRole("button", { name: "Retry" }));
        await waitFor(() => expect(streamLastOrdersMock).toHaveBeenCalledTimes(2));
    });

    it("renders audit rows and filters by selected action", async () => {
        render(<PollActionAuditPanel />);

        expect(screen.getByText("Meet Action Audit")).toBeTruthy();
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
