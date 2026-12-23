import { useEffect, useMemo, useRef, useState } from "react";
import { useSelector } from "react-redux";
import ProtectedRoute from "../ProtectedRoute";
import PushDiagnosticPanel from "../UI/PushDiagnosticPanel";
import BackendPingPanel from "../UI/BackendPingPanel";
import BackendVersionPanel from "../UI/BackendVersionPanel";
import {
    POLL_ACTION_ADD_VENUE,
    POLL_ACTION_COMPLETE,
    POLL_ACTION_CREATE,
    POLL_ACTION_DELETE_VENUE,
    POLL_ACTION_RESCHEDULE,
    POLL_ACTION_DELETE,
} from "../../dbtools/pollActionAudit";
import { LastOrdersApiError, streamLastOrders } from "../../utils/lastOrdersApi";
import { formatLocalDateTime } from "../../utils/dateTimeFormatting";
import { fetchOpenMeets, previewMeetCandidatePools } from "../../dbtools/polls";
import { DEFAULT_NOTIFICATION_SETTINGS, setAdminDeletePaused, setNotificationSetting, watchAdminDeletePaused, watchNotificationSettings } from "../../dbtools/diagnosticsConfig";
import { fetchPublicProfile } from "../../utils/publicProfiles";

const AUDIT_ACTION_FILTER_ALL = "all";
const DEFAULT_AUDIT_DAYS = 7;
const DEFAULT_AUDIT_WINDOW = `days:${DEFAULT_AUDIT_DAYS}`;
const BACKEND_AUTOMATION_ACTOR_UID = "backend:auto";
const BACKEND_AUTOMATION_ACTOR_LABEL = "Backend (automatic)";
const MEET_AUDIT_STREAM_PATH = "/api/admin/meet-action-audit/stream";
const CATALOGUE_AUDIT_STREAM_PATH = "/api/admin/catalogue-action-audit/stream";

function formatAuditTimestamp(timestampValue) {
    const date = timestampValue instanceof Date
        ? timestampValue
        : typeof timestampValue === "string"
            ? new Date(timestampValue)
            : timestampValue?.toDate?.();
    if (!date || Number.isNaN(date.getTime())) {
        return "Pending";
    }
    return formatLocalDateTime(date) || "Pending";
}

function isBackendAutomationActorUid(actorUid) {
    return actorUid === BACKEND_AUTOMATION_ACTOR_UID;
}

function formatAuditActor(entry, actorNamesByUid) {
    if (isBackendAutomationActorUid(entry.actorUid)) {
        return BACKEND_AUTOMATION_ACTOR_LABEL;
    }
    return actorNamesByUid[entry.actorUid] || entry.actorUid || "-";
}

function AutopopulateCandidateBucket({ title, rows, emptyText }) {
    return (
        <div className="col-12 col-lg-4">
            <h4 className="h6 mb-2">{title}</h4>
            {rows.length === 0 ? (
                <p className="small text-body-secondary mb-0">{emptyText}</p>
            ) : (
                <ul className="small mb-0 ps-3">
                    {rows.map((row) => (
                        <li key={`${title}-${row.id}`}>
                            <strong>{row.label || row.name || row.id}</strong>
                            {` (${row.id})`}
                            {typeof row.count === "number" ? `, wins=${row.count}` : ""}
                            {(row.lastWonDate || row.last_won_date) ? `, lastWon=${row.lastWonDate || row.last_won_date}` : ""}
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}

function AutopopulateCandidateMeetCard({ meetId, meet, refreshToken }) {
    const [pools, setPools] = useState(null);
    const [isLoading, setIsLoading] = useState(true);
    const [error, setError] = useState("");
    useEffect(() => {
        const controller = new AbortController();
        let cancelled = false;
        setIsLoading(true);
        setError("");
        setPools(null);
        previewMeetCandidatePools(meetId, controller.signal).then((value) => {
            if (!cancelled) {
                setPools(value);
                setIsLoading(false);
            }
        }).catch((previewError) => {
            if (!cancelled) {
                setError(previewError?.message || "Unable to load candidate preview. Please try again.");
                setIsLoading(false);
            }
        });
        return () => {
            cancelled = true;
            controller.abort();
        };
    }, [meetId, refreshToken]);

    return (
        <article className="card mb-3">
            <div className="card-body">
                <h3 className="h6 mb-1">Meet: {meet?.date || "Unknown date"}</h3>
                <p className="small text-body-secondary mb-3">meetId={meetId}</p>
                {isLoading && (
                    <p className="small text-body-secondary mb-0">Loading candidate venues...</p>
                )}
                {!isLoading && error && (
                    <p className="small text-danger mb-0">{error}</p>
                )}
                {!isLoading && !error && (
                    <>
                        {pools?.empty_history && <p className="small text-body-secondary">No completed history in the past year; candidate pools are empty.</p>}
                        <div className="row g-3">
                            <AutopopulateCandidateBucket
                                title="Most visited"
                                rows={pools?.most_visited || []}
                                emptyText="No most-visited candidates available."
                            />
                            <AutopopulateCandidateBucket
                                title="Least visited"
                                rows={pools?.least_visited || []}
                                emptyText="No least-visited candidates available."
                            />
                            <AutopopulateCandidateBucket
                                title="Random viable"
                                rows={pools?.general || []}
                                emptyText="No random viable candidates available."
                            />
                        </div>
                    </>
                )}
            </div>
        </article>
    );
}

export function AutopopulateCandidateListsPanel() {
    const [isEnabled, setIsEnabled] = useState(false);

    return (
        <section className="mb-4">
            <h2 className="h5 mb-2">Autopopulate Candidate Lists</h2>
            <p className="mb-3 text-body-secondary">
                Shows the three candidate pools used by Active Polls autopopulate.
            </p>
            {!isEnabled && (
                <>
                    <p className="small text-body-secondary">
                        This view performs additional ranking queries. Load it only when needed.
                    </p>
                    <button
                        type="button"
                        className="btn btn-outline-secondary btn-sm"
                        onClick={() => setIsEnabled(true)}
                    >
                        Load Candidate Lists
                    </button>
                </>
            )}
            {isEnabled && (
                <>
                    <div className="mb-3">
                        <button
                            type="button"
                            className="btn btn-outline-secondary btn-sm"
                            onClick={() => setIsEnabled(false)}
                        >
                            Hide Candidate Lists
                        </button>
                    </div>
                    <AutopopulateCandidateListsContent />
                </>
            )}
        </section>
    );
}

function AutopopulateCandidateListsContent() {
    const groupId = useSelector((state) => state.group.groupId);
    const [activeMeets, setActiveMeets] = useState([]);
    const [isLoading, setIsLoading] = useState(true);
    const [errorMessage, setErrorMessage] = useState("");
    const [refreshToken, setRefreshToken] = useState(0);
    const refreshGeneration = useRef(0);

    useEffect(() => {
        const controller = new AbortController();
        const generation = ++refreshGeneration.current;
        setIsLoading(true);
        setErrorMessage("");
        fetchOpenMeets(groupId, controller.signal).then((meets) => {
            if (!controller.signal.aborted && refreshGeneration.current === generation) {
                setActiveMeets(meets);
                setIsLoading(false);
            }
        }).catch((error) => {
            if (!controller.signal.aborted && refreshGeneration.current === generation) {
                setErrorMessage(error?.message || "Open Meets are unavailable.");
                setIsLoading(false);
            }
        });
        return () => {
            refreshGeneration.current += 1;
            controller.abort();
        };
    }, [groupId, refreshToken]);

    function refresh() {
        setRefreshToken((value) => value + 1);
    }

    return (
        <>
            <div className="mb-3">
                <button type="button" className="btn btn-outline-secondary btn-sm" onClick={refresh} disabled={isLoading && refreshToken > 0}>
                    Refresh Candidate Lists
                </button>
            </div>
            {isLoading && <p className="small text-body-secondary">Loading open Meets...</p>}
            {errorMessage && (
                <p role="alert" className="small text-danger">
                    Open Meets are unavailable: {errorMessage}{" "}
                    <button type="button" className="btn btn-link btn-sm p-0 align-baseline" onClick={refresh}>Retry</button>
                </p>
            )}
            {!isLoading && !errorMessage && activeMeets.length === 0 && (
                <p className="small text-body-secondary mb-0">No active Meets found.</p>
            )}
            {!errorMessage && activeMeets.map(([meetId, meet]) => (
                <AutopopulateCandidateMeetCard
                    key={meetId}
                    meetId={meetId}
                    meet={meet}
                    refreshToken={refreshToken}
                />
            ))}
        </>
    );
}

export function CatalogueActionAuditPanel() {
    const [entries, setEntries] = useState([]);
    const [windowSelection, setWindowSelection] = useState(DEFAULT_AUDIT_WINDOW);
    const [status, setStatus] = useState("loading");
    const [retryCount, setRetryCount] = useState(0);

    useEffect(() => {
        const controller = new AbortController();
        setEntries([]);
        setStatus("loading");
        void Promise.resolve().then(() => controller.signal.aborted ? undefined : streamLastOrders(CATALOGUE_AUDIT_STREAM_PATH, {
            query: { window: windowSelection },
            signal: controller.signal,
            onopen: async (response) => {
                const contentType = response.headers.get("content-type")?.split(";")[0].trim().toLowerCase();
                if (!response.ok || contentType !== "text/event-stream") {
                    const code = response.status === 401 ? "unauthenticated" : response.status === 403 ? "forbidden" : "catalogue_audit_unavailable";
                    throw new LastOrdersApiError(code, "Catalogue audit records are unavailable.", { status: response.status });
                }
            },
            onmessage: (event) => {
                if (controller.signal.aborted || event.event !== "catalogue_action_audit") return;
                try {
                    const payload = JSON.parse(event.data);
                    if (!Array.isArray(payload?.entries)) throw new Error("Invalid audit snapshot");
                    setEntries(payload.entries);
                    setStatus("live");
                } catch {
                    setEntries([]);
                    setStatus("error");
                    controller.abort();
                }
            },
            onclose: () => { if (!controller.signal.aborted) throw new Error("Catalogue audit stream closed."); },
            onerror: (error) => {
                if (controller.signal.aborted) return;
                if (error?.status === 401 || error?.status === 403 || ["signed_out", "unauthenticated", "forbidden"].includes(error?.code)) {
                    setEntries([]);
                    setStatus("error");
                    controller.abort();
                    throw error;
                }
                setStatus("reconnecting");
                return 5000;
            },
        })).catch(() => { if (!controller.signal.aborted) setStatus("error"); });
        return () => controller.abort();
    }, [windowSelection, retryCount]);

    return (
        <section className="mb-4">
            <h2 className="h5 mb-2">Venue and Location Audit</h2>
            <label htmlFor="catalogue-audit-window" className="form-label">Window</label>
            <select id="catalogue-audit-window" className="form-select mb-3" value={windowSelection} onChange={(event) => setWindowSelection(event.target.value)}>
                <option value="days:1">Last 24 hours</option>
                <option value="days:7">Last 7 days</option>
                <option value="days:30">Last 30 days</option>
                <option value="days:90">Last 90 days</option>
                <option value="entries:10">Last 10 entries</option>
                <option value="entries:50">Last 50 entries</option>
                <option value="entries:100">Last 100 entries</option>
            </select>
            {status === "loading" && <p role="status">Loading Venue and Location audit records...</p>}
            {status === "reconnecting" && <p role="status">Live updates interrupted. Reconnecting...</p>}
            {status === "error" && <div role="alert">Venue and Location audit records are unavailable. <button type="button" className="btn btn-outline-secondary btn-sm" onClick={() => setRetryCount((count) => count + 1)}>Retry</button></div>}
            {status === "live" && entries.length === 0 && <p>No Venue or Location audit records found.</p>}
            {entries.length > 0 && <div className="table-responsive"><table className="table table-sm align-middle">
                <thead><tr><th>Time</th><th>Action</th><th>Type</th><th>Name</th><th>Actor</th><th>Changed fields</th></tr></thead>
                <tbody>{entries.map((entry) => <tr key={entry.id}>
                    <td>{formatAuditTimestamp(entry.at)}</td><td>{entry.action_type}</td><td>{entry.resource_type}</td>
                    <td><div>{entry.resource_name || entry.resource_id}</div>{entry.resource_name && <div className="small text-body-secondary">{entry.resource_id}</div>}</td><td>{entry.actor_uid}</td><td>{entry.changed_fields?.join(", ") || "-"}</td>
                </tr>)}</tbody>
            </table></div>}
        </section>
    );
}

export function PollActionAuditPanel() {
    const [auditEntries, setAuditEntries] = useState([]);
    const [actorNamesByUid, setActorNamesByUid] = useState({});
    const [actionFilter, setActionFilter] = useState(AUDIT_ACTION_FILTER_ALL);
    const [windowSelection, setWindowSelection] = useState(DEFAULT_AUDIT_WINDOW);
    const [isLoading, setIsLoading] = useState(true);
    const [errorMessage, setErrorMessage] = useState("");
    const [connectionState, setConnectionState] = useState("connecting");
    const [retryCount, setRetryCount] = useState(0);

    useEffect(() => {
        const controller = new AbortController();
        setIsLoading(true);
        setErrorMessage("");
        setConnectionState("connecting");
        const fail = (message) => {
            if (controller.signal.aborted) return;
            setErrorMessage(message || "Unable to load Meet audit records.");
            setIsLoading(false);
            setConnectionState("error");
            controller.abort();
        };
        try {
            void Promise.resolve(streamLastOrders(MEET_AUDIT_STREAM_PATH, {
                query: { window: windowSelection },
                signal: controller.signal,
                onopen: async (response) => {
                    const contentType = response.headers.get("content-type")?.split(";")[0].trim().toLowerCase();
                    if (response.ok && contentType === "text/event-stream") {
                        setConnectionState("live");
                        return;
                    }
                    const code = response.status === 401 ? "unauthenticated" :
                        response.status === 403 ? "forbidden" : "meet_audit_unavailable";
                    throw new LastOrdersApiError(code, "Meet audit records are temporarily unavailable.", { status: response.status });
                },
                onmessage: (event) => {
                    if (controller.signal.aborted || event.event !== "meet_action_audit") return;
                    try {
                        const payload = JSON.parse(event.data);
                        if (!Array.isArray(payload?.entries)) throw new Error("entries must be an array");
                        const entries = payload.entries.map((entry) => ({
                            id: entry.id,
                            at: entry.at,
                            actionType: entry.action_type,
                            pollId: entry.meet_id,
                            actorUid: entry.actor_uid,
                            pollDate: entry.meet_date,
                            selectedVenueId: entry.selected_venue_id,
                            venueName: entry.venue_name,
                            restaurantId: entry.restaurant_id,
                            restaurantTime: entry.restaurant_time,
                        }));
                        setAuditEntries(entries);
                        setIsLoading(false);
                        setErrorMessage("");
                        setConnectionState("live");
                    } catch (error) {
                        fail(error?.message || "Last Orders returned an invalid Meet audit snapshot.");
                    }
                },
                onclose: () => {
                    if (!controller.signal.aborted) throw new Error("Meet audit stream closed unexpectedly.");
                },
                onerror: (error) => {
                    if (controller.signal.aborted) return;
                    const permanent = error instanceof LastOrdersApiError
                        && ["signed_out", "unauthenticated", "forbidden"].includes(error.code);
                    if (permanent) {
                        fail(error.message);
                        throw error;
                    }
                    setConnectionState("reconnecting");
                    return 5000;
                },
            })).catch((error) => fail(error?.message || "Unable to connect to Meet audit records."));
        } catch (error) {
            fail(error?.message || "Unable to connect to Meet audit records.");
        }
        return () => controller.abort();
    }, [retryCount, windowSelection]);

    const filteredEntries = useMemo(() => {
        if (actionFilter === AUDIT_ACTION_FILTER_ALL) {
            return auditEntries;
        }
        return auditEntries.filter((entry) => entry.actionType === actionFilter);
    }, [actionFilter, auditEntries]);

    useEffect(() => {
        const actorUids = Array.from(
            new Set(
                auditEntries
                    .map((entry) => entry.actorUid)
                    .filter(
                        (uid) =>
                            typeof uid === "string"
                            && uid.length > 0
                            && !isBackendAutomationActorUid(uid)
                    )
            )
        );

        if (actorUids.length === 0) {
            return;
        }

        const missingUids = actorUids.filter((uid) => !(uid in actorNamesByUid));
        if (missingUids.length === 0) {
            return;
        }

        let cancelled = false;
        const loadActorNames = async () => {
            const nextNames = {};
            await Promise.all(
                missingUids.map(async (uid) => {
                    try {
                        const profile = await fetchPublicProfile(uid);
                        const displayName =
                            typeof profile?.name === "string" && profile.name.length > 0
                                ? profile.name
                                : null;
                        if (displayName) {
                            nextNames[uid] = displayName;
                        }
                    } catch {
                        // Fall back to uid when profile lookup fails.
                    }
                })
            );

            if (!cancelled && Object.keys(nextNames).length > 0) {
                setActorNamesByUid((current) => ({ ...current, ...nextNames }));
            }
        };

        void loadActorNames();
        return () => {
            cancelled = true;
        };
    }, [actorNamesByUid, auditEntries]);

    const summaryLabel = useMemo(() => {
        if (actionFilter === POLL_ACTION_CREATE) {
            return "Showing Meet creation events";
        }
        if (actionFilter === POLL_ACTION_COMPLETE) {
            return "Showing Meet completion events";
        }
        if (actionFilter === POLL_ACTION_ADD_VENUE) {
            return "Showing venue add events";
        }
        if (actionFilter === POLL_ACTION_DELETE_VENUE) {
            return "Showing venue delete events";
        }
        if (actionFilter === POLL_ACTION_RESCHEDULE) {
            return "Showing Meet reschedule events";
        }
        if (actionFilter === POLL_ACTION_DELETE) {
            return "Showing Meet deletion events";
        }
        return "Showing all Meet action events";
    }, [actionFilter]);

    return (
        <section className="mb-4">
            <h2 className="h5 mb-2">Meet Action Audit</h2>
            <p className="mb-3 text-body-secondary">
                Trace actions taken on Meets.
            </p>
            <div className="row g-2 mb-3">
                <div className="col-12 col-md-4">
                    <label htmlFor="audit-action-filter" className="form-label mb-1">Action</label>
                    <select
                        id="audit-action-filter"
                        className="form-select"
                        value={actionFilter}
                        onChange={(event) => setActionFilter(event.target.value)}
                    >
                        <option value={AUDIT_ACTION_FILTER_ALL}>All actions</option>
                        <option value={POLL_ACTION_CREATE}>Create</option>
                        <option value={POLL_ACTION_COMPLETE}>Complete</option>
                        <option value={POLL_ACTION_ADD_VENUE}>Add venue</option>
                        <option value={POLL_ACTION_DELETE_VENUE}>Delete venue</option>
                        <option value={POLL_ACTION_RESCHEDULE}>Reschedule Meet</option>
                        <option value={POLL_ACTION_DELETE}>Delete Meet</option>
                    </select>
                </div>
                <div className="col-12 col-md-4">
                    <label htmlFor="audit-days-window" className="form-label mb-1">Window</label>
                    <select
                        id="audit-days-window"
                        className="form-select"
                        value={windowSelection}
                        onChange={(event) => setWindowSelection(event.target.value)}
                    >
                        <option value="days:1">Last 24 hours</option>
                        <option value="days:7">Last 7 days</option>
                        <option value="days:30">Last 30 days</option>
                        <option value="days:90">Last 90 days</option>
                        <option value="entries:10">Last 10 entries</option>
                        <option value="entries:50">Last 50 entries</option>
                        <option value="entries:100">Last 100 entries</option>
                    </select>
                </div>
            </div>
            <p className="small text-body-secondary mb-2">{summaryLabel}</p>
            {isLoading && <p className="small text-body-secondary">Loading audit records...</p>}
            {!isLoading && errorMessage && (
                <div role="alert" className="small text-danger mb-2">
                    <p className="mb-2">{errorMessage}</p>
                    <button type="button" className="btn btn-outline-secondary btn-sm" onClick={() => setRetryCount((count) => count + 1)}>
                        Retry
                    </button>
                </div>
            )}
            {!errorMessage && connectionState === "reconnecting" && (
                <p role="status" className="small text-warning mb-2">
                    {isLoading ? "Unable to connect. Reconnecting..." : "Live updates interrupted. Reconnecting; showing the last available records."}
                </p>
            )}
            {!errorMessage && connectionState === "live" && !isLoading && (
                <p role="status" className="small text-body-secondary mb-2">Live updates connected.</p>
            )}
            {!isLoading && !errorMessage && filteredEntries.length === 0 && (
                <p className="small text-body-secondary mb-0">No matching Meet audit records found.</p>
            )}
            {!isLoading && !errorMessage && filteredEntries.length > 0 && (
                <div className="table-responsive">
                    <table className="table table-sm align-middle">
                        <thead>
                            <tr>
                                <th scope="col">Time</th>
                                <th scope="col">Action</th>
                                <th scope="col">Meet</th>
                                <th scope="col">Actor</th>
                                <th scope="col">Details</th>
                            </tr>
                        </thead>
                        <tbody>
                            {filteredEntries.map((entry) => (
                                <tr key={entry.id}>
                                    <td>{formatAuditTimestamp(entry.at)}</td>
                                    <td>{entry.actionType || "unknown"}</td>
                                    <td>
                                        <div>{entry.pollId || "-"}</div>
                                        <div className="small text-body-secondary">{entry.pollDate || "-"}</div>
                                    </td>
                                    <td>
                                        <div>{formatAuditActor(entry, actorNamesByUid)}</div>
                                        {!isBackendAutomationActorUid(entry.actorUid)
                                            && actorNamesByUid[entry.actorUid] && (
                                                <div className="small text-body-secondary">{entry.actorUid}</div>
                                            )}
                                    </td>
                                    <td>
                                        {entry.selectedVenueId
                                            ? `venue=${entry.selectedVenueId}${entry.venueName ? ` (${entry.venueName})` : ""}${entry.actionType === POLL_ACTION_COMPLETE && entry.restaurantId ? `, restaurant=${entry.restaurantId}` : ""}`
                                            : "-"}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
        </section>
    );
}

export function EmailSuppressionPanel() {
    const [confirmedSettings, setSettings] = useState(DEFAULT_NOTIFICATION_SETTINGS);
    const [pendingSetting, setPendingSetting] = useState(null);
    const settings = pendingSetting
        ? { ...confirmedSettings, [pendingSetting.field]: pendingSetting.value }
        : confirmedSettings;
    const silenced = settings.SilenceNotifications;
    const [isLoading, setIsLoading] = useState(true);
    const [isWriting, setIsWriting] = useState(false);
    const isSaving = isWriting || pendingSetting !== null;
    const [readError, setReadError] = useState("");
    const [writeError, setWriteError] = useState("");

    useEffect(() => watchNotificationSettings((value) => {
        setSettings(value);
        setPendingSetting((pending) => pending && value[pending.field] !== pending.value ? pending : null);
        setIsLoading(false);
        setReadError("");
    }, (error) => {
        setPendingSetting(null);
        setReadError(error?.message || "Unable to load notification settings.");
        setIsLoading(false);
    }), []);

    async function save(field, value) {
        setPendingSetting({ field, value });
        setIsWriting(true);
        setWriteError("");
        try {
            await setNotificationSetting(field, value);
        } catch (error) {
            setPendingSetting(null);
            setWriteError(error?.message || "Unable to save notification settings.");
        } finally {
            setIsWriting(false);
        }
    }

    return (
        <section className="mb-4" aria-labelledby="email-suppression-heading">
            <h2 id="email-suppression-heading" className="h5 mb-2">Notifications</h2>
            <div className="form-check mb-2">
                <input id="silence-email-notifications" type="checkbox" className="form-check-input"
                    checked={silenced} disabled={isLoading || isSaving || Boolean(readError)}
                    onChange={(event) => save("SilenceNotifications", event.target.checked)} />
                <label htmlFor="silence-email-notifications" className="form-check-label">Silence notifications</label>
            </div>
            <div className="form-check mb-2">
                <input id="notify-poll-actor" type="checkbox" className="form-check-input"
                    checked={settings.NotifyPollActorWhenSilenced} disabled={!silenced || isLoading || isSaving || Boolean(readError)}
                    onChange={(event) => save("NotifyPollActorWhenSilenced", event.target.checked)} />
                <label htmlFor="notify-poll-actor" className="form-check-label">Notify poll actor while silenced</label>
            </div>
            <div className="form-check mb-2">
                <input id="keep-chat-notifications" type="checkbox" className="form-check-input"
                    checked={settings.KeepChatNotificationsWhenSilenced} disabled={!silenced || isLoading || isSaving || Boolean(readError)}
                    onChange={(event) => save("KeepChatNotificationsWhenSilenced", event.target.checked)} />
                <label htmlFor="keep-chat-notifications" className="form-check-label">Keep chat notifications while silenced</label>
            </div>
            <p role="status" className="small mb-2">
                {isLoading ? "Loading..." : isSaving ? "Saving..." : readError ? "Notification setting unavailable."
                    : silenced ? "Last Orders notifications silenced except enabled exceptions. Test notifications remain silenced."
                        : "Last Orders email and push notifications enabled."}
            </p>
            {silenced && settings.NotifyPollActorWhenSilenced && <p className="small mb-2">Live opening notifications to the poll creator and initial completion notifications to the completer, respecting personal preferences.</p>}
            {silenced && settings.KeepChatNotificationsWhenSilenced && <p className="small mb-2">Chat pushes remain live for their usual recipients.</p>}
            <p className="small text-body-secondary mb-2">Legacy backend notifications remain active.</p>
            {(readError || writeError) && <p role="alert" className="small text-danger mb-0">{readError || writeError}</p>}
        </section>
    );
}

export function AdminDeletePanel() {
    const [paused, setPaused] = useState(false);
    const [isLoading, setIsLoading] = useState(true);
    const [isSaving, setIsSaving] = useState(false);
    const [readError, setReadError] = useState("");
    const [writeError, setWriteError] = useState("");

    useEffect(() => watchAdminDeletePaused((value) => {
        setPaused(value);
        setIsLoading(false);
        setReadError("");
    }, (error) => {
        setReadError(error?.message || "Unable to load admin deletion settings.");
        setIsLoading(false);
    }), []);

    async function save(value) {
        setIsSaving(true);
        setWriteError("");
        try {
            await setAdminDeletePaused(value);
        } catch (error) {
            setWriteError(error?.message || "Unable to save admin deletion settings.");
        } finally {
            setIsSaving(false);
        }
    }

    return (
        <section className="mb-4" aria-labelledby="admin-delete-heading">
            <h2 id="admin-delete-heading" className="h5 mb-2">Admin Deletions</h2>
            <div className="form-check mb-2">
                <input id="pause-admin-deletions" type="checkbox" className="form-check-input"
                    checked={paused} disabled={isLoading || isSaving || Boolean(readError)}
                    onChange={(event) => save(event.target.checked)} />
                <label htmlFor="pause-admin-deletions" className="form-check-label">Pause admin deletions</label>
            </div>
            <p role="status" className="small mb-2">
                {isLoading ? "Loading..." : isSaving ? "Saving..." : readError ? "Admin deletion setting unavailable."
                    : paused ? "Admin deletion processing paused." : "Admin deletion processing enabled."}
            </p>
            <p className="small text-body-secondary mb-2">
                Pausing prevents new deletion work from being dispatched. Requests remain pending until resumed;
                already-dispatched work is not cancelled.
            </p>
            {(readError || writeError) && <p role="alert" className="small text-danger mb-0">{readError || writeError}</p>}
        </section>
    );
}

export function AdminConfigPage() {
    return (
        <div className="py-3">
            <h1 className="h3 mb-4">Config</h1>
            <EmailSuppressionPanel />
            <AdminDeletePanel />
        </div>
    );
}

export function AdminLogsPage() {
    return (
        <div className="py-3">
            <h1 className="h3 mb-4">Logs</h1>
            <PollActionAuditPanel />
            <CatalogueActionAuditPanel />
        </div>
    );
}

function DiagnosticsPage() {
    const uid = useSelector((state) => state.auth.uid);

    return (
        <div className="py-3">
            <h1 className="h3 mb-4">Diagnostics</h1>

            <BackendVersionPanel />
            <BackendPingPanel />

            {uid && (
                <PushDiagnosticPanel timeoutMs={60000} preSendDelaySeconds={5} />
            )}

            <AutopopulateCandidateListsPanel />
        </div>
    );
}

export default ProtectedRoute(DiagnosticsPage, "admin", "/");
