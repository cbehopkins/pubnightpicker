import { useEffect, useState } from "react";
import { Alert, Button, Card, Form } from "react-bootstrap";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { getUserFacingErrorMessage } from "../../permissions";

const WEEKDAYS = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];
const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const DEFAULT_SCHEDULE = {
    frequency: "daily",
    interval: 1,
    time: "16:00",
    timezone: "Europe/London",
};

function scheduleFromPayload(value) {
    if (!value || typeof value !== "object") return null;
    const schedule = {
        frequency: typeof value.frequency === "string" ? value.frequency : "daily",
        interval: Number.isInteger(value.interval) && value.interval >= 1 ? value.interval : 1,
        time: typeof value.time === "string" ? value.time : "16:00",
        timezone: typeof value.timezone === "string" ? value.timezone : "Europe/London",
    };
    if (value.weekdays) schedule.weekdays = Array.isArray(value.weekdays) ? [...value.weekdays] : [];
    if (value.month_day !== undefined) schedule.month_day = value.month_day;
    if (value.weekday !== undefined) schedule.weekday = value.weekday;
    if (value.nth !== undefined) schedule.nth = value.nth;
    if (value.month !== undefined) schedule.month = value.month;
    return schedule;
}

function copySchedule(schedule) {
    if (!schedule) return null;
    return { ...schedule, weekdays: Array.isArray(schedule.weekdays) ? [...schedule.weekdays] : undefined };
}

function serializeSchedule(schedule) {
    if (!schedule) return null;
    const result = {
        frequency: schedule.frequency,
        interval: schedule.interval,
        time: schedule.time,
        timezone: schedule.timezone,
    };
    if (schedule.frequency === "weekly") result.weekdays = [...(schedule.weekdays ?? [])];
    if (schedule.frequency === "monthly" || schedule.frequency === "yearly") {
        if (schedule.weekday !== undefined && schedule.nth !== undefined) {
            result.weekday = schedule.weekday;
            result.nth = schedule.nth;
        } else {
            result.month_day = schedule.month_day ?? 1;
        }
    }
    if (schedule.frequency === "yearly") result.month = schedule.month ?? 1;
    return result;
}

function validateSchedule(schedule) {
    if (!schedule) return "";
    if (!Number.isInteger(schedule.interval) || schedule.interval < 1) return "Repeat interval must be a whole number of at least 1.";
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(schedule.time)) return "Time must use 24-hour HH:MM format.";
    if (!schedule.timezone.trim()) return "Timezone is required.";
    if (schedule.frequency === "weekly" && (!schedule.weekdays || schedule.weekdays.length === 0)) return "Choose at least one weekday.";
    if (schedule.frequency === "monthly" || schedule.frequency === "yearly") {
        if (schedule.weekday !== undefined) {
            if (!Number.isInteger(schedule.weekday) || schedule.weekday < 0 || schedule.weekday > 6) return "Month weekday must be from 0 to 6.";
            if (!Number.isInteger(schedule.nth) || (schedule.nth < 1 || schedule.nth > 5) && schedule.nth !== -1) return "Ordinal must be 1, 2, 3, 4, 5, or -1.";
        } else if (schedule.month_day < 1 || schedule.month_day > 31) return "Month day must be from 1 to 31.";
    }
    if (schedule.frequency === "yearly" && (schedule.month < 1 || schedule.month > 12)) return "Month must be from 1 to 12.";
    return "";
}

function schedulesEqual(left, right) {
    if (left === null || right === null) return left === right;
    if (left.frequency !== right.frequency || left.interval !== right.interval || left.time !== right.time || left.timezone !== right.timezone) return false;
    if (left.month !== right.month || left.month_day !== right.month_day || left.weekday !== right.weekday || left.nth !== right.nth) return false;
    const leftWeekdays = left.weekdays ?? [];
    const rightWeekdays = right.weekdays ?? [];
    return leftWeekdays.length === rightWeekdays.length && leftWeekdays.every((weekday, index) => weekday === rightWeekdays[index]);
}

export default function GroupProperties() {
    const [groups, setGroups] = useState([]);
    const [groupId, setGroupId] = useState("");
    const [template, setTemplate] = useState("");
    const [savedTemplate, setSavedTemplate] = useState("");
    const [locations, setLocations] = useState([]);
    const [historicalLocation, setHistoricalLocation] = useState(null);
    const [defaultLocationID, setDefaultLocationID] = useState("");
    const [savedDefaultLocationID, setSavedDefaultLocationID] = useState("");
    const [schedule, setSchedule] = useState(null);
    const [savedSchedule, setSavedSchedule] = useState(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [error, setError] = useState("");

    const loadGroups = async () => {
        setLoading(true);
        setError("");
        try {
            const payload = await requestLastOrders("api/groups", { method: "GET", allowAnonymous: true });
            const loaded = Array.isArray(payload?.groups) ? payload.groups : [];
            setGroups(loaded);
            const initial = loaded.find((group) => group.name === "ampubnight") ?? loaded[0];
            setGroupId(initial?.id ?? "");
        } catch (loadError) {
            setError(getUserFacingErrorMessage(loadError, "Unable to load Groups."));
        } finally {
            setLoading(false);
        }
    };

    useEffect(() => {
        void loadGroups();
        const loadLocations = async () => {
            try {
                const payload = await requestLastOrders("api/locations", { method: "GET", allowAnonymous: true });
                setLocations(Array.isArray(payload?.locations) ? payload.locations : []);
            } catch (loadError) {
                setError(getUserFacingErrorMessage(loadError, "Unable to load Locations."));
            }
        };
        void loadLocations();
    }, []);

    useEffect(() => {
        if (!groupId) {
            setTemplate("");
            setSavedTemplate("");
            return;
        }
        let active = true;
        const loadSettings = async () => {
            setLoading(true);
            setError("");
            try {
                const payload = await requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/settings`, { method: "GET" });
                if (!active) return;
                const value = typeof payload?.meet_complete_template === "string" ? payload.meet_complete_template : "";
                const defaultID = typeof payload?.default_location_id === "string" ? payload.default_location_id : "";
                const loadedSchedule = scheduleFromPayload(payload?.automatic_meet_completion_schedule);
                setTemplate(value);
                setSavedTemplate(value);
                setDefaultLocationID(defaultID);
                setSavedDefaultLocationID(defaultID);
                setSchedule(copySchedule(loadedSchedule));
                setSavedSchedule(copySchedule(loadedSchedule));
            } catch (loadError) {
                if (!active) return;
                setTemplate("");
                setSavedTemplate("");
                setDefaultLocationID("");
                setSavedDefaultLocationID("");
                setSchedule(null);
                setSavedSchedule(null);
                setError(getUserFacingErrorMessage(loadError, "Unable to load this Group's properties."));
            } finally {
                if (active) setLoading(false);
            }
        };
        void loadSettings();
        return () => { active = false; };
    }, [groupId]);

    useEffect(() => {
        if (!defaultLocationID || locations.some((location) => location.id === defaultLocationID)) {
            setHistoricalLocation(null);
            return;
        }
        let active = true;
        const loadHistoricalLocation = async () => {
            try {
                const payload = await requestLastOrders(`api/locations/${encodeURIComponent(defaultLocationID)}`, { method: "GET", allowAnonymous: true });
                if (active && payload?.deleted_at) setHistoricalLocation(payload);
                else if (active) setHistoricalLocation(null);
            } catch {
                if (active) setHistoricalLocation(null);
            }
        };
        void loadHistoricalLocation();
        return () => { active = false; };
    }, [defaultLocationID, locations]);

    const dirty = template !== savedTemplate || defaultLocationID !== savedDefaultLocationID || !schedulesEqual(schedule, savedSchedule);

    const discard = () => {
        if (dirty && !window.confirm("Discard unsaved changes?")) return;
        setTemplate(savedTemplate);
        setDefaultLocationID(savedDefaultLocationID);
        setSchedule(copySchedule(savedSchedule));
        setError("");
    };

    const save = async (event) => {
        event.preventDefault();
        if (!groupId) return;
        setSaving(true);
        setError("");
        const scheduleError = validateSchedule(schedule);
        if (scheduleError) {
            setError(scheduleError);
            setSaving(false);
            return;
        }
        try {
            const body = {};
            if (template !== savedTemplate) body.meet_complete_template = template;
            if (defaultLocationID !== savedDefaultLocationID) body.default_location_id = defaultLocationID || null;
            if (!schedulesEqual(schedule, savedSchedule)) body.automatic_meet_completion_schedule = serializeSchedule(schedule);
            const payload = await requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/settings`, {
                method: "PATCH",
                body,
            });
            const value = typeof payload?.meet_complete_template === "string" ? payload.meet_complete_template : template;
            const defaultValue = typeof payload?.default_location_id === "string" ? payload.default_location_id : (payload?.default_location_id === null ? "" : defaultLocationID);
            setTemplate(value);
            setSavedTemplate(value);
            setDefaultLocationID(defaultValue);
            setSavedDefaultLocationID(defaultValue);
            const savedValue = scheduleFromPayload(payload?.automatic_meet_completion_schedule);
            setSchedule(copySchedule(savedValue));
            setSavedSchedule(copySchedule(savedValue));
        } catch (saveError) {
            setError(getUserFacingErrorMessage(saveError, "Unable to save Group properties."));
        } finally {
            setSaving(false);
        }
    };

    return (
        <div>
            {error && <Alert variant="danger">{error}</Alert>}
            <Card>
                <Card.Header>Group properties</Card.Header>
                <Card.Body>
                    <Form onSubmit={save}>
                        <Form.Group className="mb-3" controlId="group-properties-group">
                            <Form.Label>Group</Form.Label>
                            <Form.Select value={groupId} onChange={(event) => setGroupId(event.target.value)} disabled={loading || saving}>
                                {groups.map((group) => <option key={group.id} value={group.id}>{group.name}</option>)}
                            </Form.Select>
                        </Form.Group>
                        <Form.Group className="mb-3" controlId="group-properties-location">
                            <Form.Label>Default Location</Form.Label>
                            <Form.Select value={defaultLocationID} onChange={(event) => setDefaultLocationID(event.target.value)} disabled={loading || saving || !groupId}>
                                <option value="">None</option>
                                {locations.map((location) => <option key={location.id} value={location.id}>{location.name}</option>)}
                                {historicalLocation && <option value={historicalLocation.id}>{historicalLocation.name} (deleted)</option>}
                            </Form.Select>
                        </Form.Group>
                        <Form.Group className="mb-3" controlId="group-properties-schedule-enabled">
                            <Form.Check
                                type="checkbox"
                                id="group-properties-schedule-enabled"
                                label="Enable Autocomplete Schedule"
                                checked={schedule !== null}
                                onChange={(event) => setSchedule(event.target.checked ? copySchedule(DEFAULT_SCHEDULE) : null)}
                                disabled={loading || saving || !groupId}
                            />
                        </Form.Group>
                        {schedule && (
                            <>
                                <div className="d-flex flex-wrap align-items-center gap-2 mb-3">
                                    <Form.Label htmlFor="group-properties-interval" className="mb-0">Repeat every</Form.Label>
                                    <Form.Control
                                        id="group-properties-interval"
                                        type="number"
                                        min="1"
                                        step="1"
                                        style={{ width: "5rem" }}
                                        value={schedule.interval}
                                        onChange={(event) => setSchedule({ ...schedule, interval: Number(event.target.value) })}
                                        disabled={loading || saving}
                                    />
                                    <Form.Select
                                        aria-label="Frequency"
                                        className="w-auto"
                                        value={schedule.frequency}
                                        onChange={(event) => {
                                            const frequency = event.target.value;
                                            if (frequency === "weekly") setSchedule({ ...schedule, frequency, weekdays: schedule.weekdays ?? [0] });
                                            else if (frequency === "monthly") setSchedule({ frequency, interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, month_day: schedule.month_day ?? 1 });
                                            else if (frequency === "yearly") setSchedule({ frequency, interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, month: schedule.month ?? 1, month_day: schedule.month_day ?? 1 });
                                            else setSchedule({ frequency, interval: schedule.interval, time: schedule.time, timezone: schedule.timezone });
                                        }}
                                        disabled={loading || saving}
                                    >
                                        <option value="daily">{schedule.interval === 1 ? "day" : "days"}</option>
                                        <option value="weekly">{schedule.interval === 1 ? "week" : "weeks"}</option>
                                        <option value="monthly">{schedule.interval === 1 ? "month" : "months"}</option>
                                        <option value="yearly">{schedule.interval === 1 ? "year" : "years"}</option>
                                    </Form.Select>
                                </div>
                                <Form.Group className="mb-3" controlId="group-properties-time">
                                    <Form.Label>Time</Form.Label>
                                    <Form.Control
                                        type="time"
                                        step="60"
                                        value={schedule.time}
                                        onChange={(event) => setSchedule({ ...schedule, time: event.target.value })}
                                        disabled={loading || saving}
                                    />
                                </Form.Group>
                                <Form.Group className="mb-3" controlId="group-properties-timezone">
                                    <Form.Label>Timezone</Form.Label>
                                    <Form.Control
                                        type="text"
                                        value={schedule.timezone}
                                        onChange={(event) => setSchedule({ ...schedule, timezone: event.target.value })}
                                        disabled={loading || saving}
                                    />
                                </Form.Group>
                                {schedule.frequency === "weekly" && (
                                    <Form.Group className="mb-3" controlId="group-properties-weekdays">
                                        <Form.Label>Weekdays</Form.Label>
                                        <div>
                                            {WEEKDAYS.map((weekday, index) => (
                                                <Form.Check
                                                    inline
                                                    key={weekday}
                                                    type="checkbox"
                                                    id={`group-properties-weekday-${index}`}
                                                    label={weekday}
                                                    checked={(schedule.weekdays ?? []).includes(index)}
                                                    onChange={(event) => {
                                                        const weekdays = new Set(schedule.weekdays ?? []);
                                                        if (event.target.checked) weekdays.add(index);
                                                        else weekdays.delete(index);
                                                        setSchedule({ ...schedule, weekdays: [...weekdays].sort((left, right) => left - right) });
                                                    }}
                                                    disabled={loading || saving}
                                                />
                                            ))}
                                        </div>
                                    </Form.Group>
                                )}
                                {schedule.frequency === "monthly" && (
                                    <>
                                        <Form.Group className="mb-3" controlId="group-properties-monthly-mode">
                                            <Form.Label>Monthly rule</Form.Label>
                                            <div>
                                                <Form.Check
                                                    type="radio"
                                                    id="monthly-fixed"
                                                    name="monthly-mode"
                                                    label="Fixed day"
                                                    checked={schedule.weekday === undefined}
                                                    onChange={() => setSchedule({ frequency: "monthly", interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, month_day: schedule.month_day ?? 1 })}
                                                    disabled={loading || saving}
                                                />
                                                <Form.Check
                                                    type="radio"
                                                    id="monthly-weekday"
                                                    name="monthly-mode"
                                                    label="Specific weekday"
                                                    checked={schedule.weekday !== undefined}
                                                    onChange={() => setSchedule({ frequency: "monthly", interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, weekday: schedule.weekday ?? 0, nth: schedule.nth ?? 1 })}
                                                    disabled={loading || saving}
                                                />
                                            </div>
                                        </Form.Group>
                                        {schedule.weekday === undefined ? (
                                            <Form.Group className="mb-3" controlId="group-properties-month-day">
                                                <Form.Label>Day of Month</Form.Label>
                                                <Form.Control
                                                    type="number"
                                                    min="1"
                                                    max="31"
                                                    value={schedule.month_day ?? 1}
                                                    onChange={(event) => setSchedule({ ...schedule, month_day: Number(event.target.value) })}
                                                    disabled={loading || saving}
                                                />
                                            </Form.Group>
                                        ) : (
                                            <>
                                                <Form.Group className="mb-3" controlId="group-properties-month-weekday">
                                                    <Form.Label>Month weekday</Form.Label>
                                                    <Form.Select value={schedule.weekday} onChange={(event) => setSchedule({ ...schedule, weekday: Number(event.target.value) })} disabled={loading || saving}>
                                                        {WEEKDAYS.map((weekday, index) => <option key={weekday} value={index}>{weekday}</option>)}
                                                    </Form.Select>
                                                </Form.Group>
                                                <Form.Group className="mb-3" controlId="group-properties-month-ordinal">
                                                    <Form.Label>Ordinal</Form.Label>
                                                    <Form.Select value={schedule.nth} onChange={(event) => setSchedule({ ...schedule, nth: Number(event.target.value) })} disabled={loading || saving}>
                                                        {[1, 2, 3, 4, 5].map((nth) => <option key={nth} value={nth}>{nth}</option>)}
                                                        <option value="-1">Last</option>
                                                    </Form.Select>
                                                </Form.Group>
                                            </>
                                        )}
                                    </>
                                )}
                                {schedule.frequency === "yearly" && (
                                    <>
                                        <Form.Group className="mb-3" controlId="group-properties-year-month">
                                            <Form.Label>Month</Form.Label>
                                            <Form.Select value={schedule.month ?? 1} onChange={(event) => setSchedule({ ...schedule, month: Number(event.target.value) })} disabled={loading || saving}>
                                                {MONTHS.map((month, index) => <option key={month} value={index + 1}>{month}</option>)}
                                            </Form.Select>
                                        </Form.Group>
                                        <Form.Group className="mb-3" controlId="group-properties-yearly-mode">
                                            <Form.Label>Yearly rule</Form.Label>
                                            <div>
                                                <Form.Check
                                                    type="radio"
                                                    id="yearly-fixed"
                                                    name="yearly-mode"
                                                    label="Fixed day"
                                                    checked={schedule.weekday === undefined}
                                                    onChange={() => setSchedule({ frequency: "yearly", interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, month: schedule.month ?? 1, month_day: schedule.month_day ?? 1 })}
                                                    disabled={loading || saving}
                                                />
                                                <Form.Check
                                                    type="radio"
                                                    id="yearly-weekday"
                                                    name="yearly-mode"
                                                    label="Specific weekday"
                                                    checked={schedule.weekday !== undefined}
                                                    onChange={() => setSchedule({ frequency: "yearly", interval: schedule.interval, time: schedule.time, timezone: schedule.timezone, month: schedule.month ?? 1, weekday: schedule.weekday ?? 0, nth: schedule.nth ?? 1 })}
                                                    disabled={loading || saving}
                                                />
                                            </div>
                                        </Form.Group>
                                        {schedule.weekday === undefined ? (
                                            <Form.Group className="mb-3" controlId="group-properties-year-month-day">
                                                <Form.Label>Day of Month</Form.Label>
                                                <Form.Control type="number" min="1" max="31" value={schedule.month_day ?? 1} onChange={(event) => setSchedule({ ...schedule, month_day: Number(event.target.value) })} disabled={loading || saving} />
                                            </Form.Group>
                                        ) : (
                                            <>
                                                <Form.Group className="mb-3" controlId="group-properties-year-weekday">
                                                    <Form.Label>Year weekday</Form.Label>
                                                    <Form.Select value={schedule.weekday} onChange={(event) => setSchedule({ ...schedule, weekday: Number(event.target.value) })} disabled={loading || saving}>
                                                        {WEEKDAYS.map((weekday, index) => <option key={weekday} value={index}>{weekday}</option>)}
                                                    </Form.Select>
                                                </Form.Group>
                                                <Form.Group className="mb-3" controlId="group-properties-year-ordinal">
                                                    <Form.Label>Ordinal</Form.Label>
                                                    <Form.Select value={schedule.nth} onChange={(event) => setSchedule({ ...schedule, nth: Number(event.target.value) })} disabled={loading || saving}>
                                                        {[1, 2, 3, 4, 5].map((nth) => <option key={nth} value={nth}>{nth}</option>)}
                                                        <option value="-1">Last</option>
                                                    </Form.Select>
                                                </Form.Group>
                                            </>
                                        )}
                                    </>
                                )}
                            </>
                        )}
                        <Form.Group className="mb-3" controlId="group-properties-template">
                            <Form.Label>Meet Complete Template</Form.Label>
                            <Form.Control
                                as="textarea"
                                rows={8}
                                value={template}
                                onChange={(event) => setTemplate(event.target.value)}
                                disabled={loading || saving || !groupId}
                            />
                        </Form.Group>
                        {dirty && <p className="text-body-secondary mb-3">Unsaved changes</p>}
                        <div className="d-flex gap-2">
                            <Button type="submit" disabled={loading || saving || !groupId || !dirty}>Save changes</Button>
                            <Button type="button" variant="secondary" onClick={discard} disabled={loading || saving || !dirty}>Discard changes</Button>
                        </div>
                    </Form>
                </Card.Body>
            </Card>
        </div>
    );
}
