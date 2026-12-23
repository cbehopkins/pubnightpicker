import { useEffect, useRef, useState } from "react";
import { Button, Card, Col, Form as BsForm, Row, Table } from "react-bootstrap";
import { Form as RouterForm, useActionData, useNavigate, useNavigation } from "react-router-dom";
import { domainVenueApiFieldNames } from "../../utils/venueApiFields";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import { useVenuesState } from "../../hooks/useVenues";

const VenueTypes = ["pub", "restaurant", "event"];
const RecurrenceFrequencies = ["none", "once", "weekly", "monthly", "yearly"];
const WeekdayOptions = [
  ["0", "Monday"],
  ["1", "Tuesday"],
  ["2", "Wednesday"],
  ["3", "Thursday"],
  ["4", "Friday"],
  ["5", "Saturday"],
  ["6", "Sunday"],
];
const MonthlyOrdinalOptions = [
  ["1", "First"],
  ["2", "Second"],
  ["3", "Third"],
  ["4", "Fourth"],
  ["-1", "Last"],
];
const YearMonthOptions = [
  ["1", "January"],
  ["2", "February"],
  ["3", "March"],
  ["4", "April"],
  ["5", "May"],
  ["6", "June"],
  ["7", "July"],
  ["8", "August"],
  ["9", "September"],
  ["10", "October"],
  ["11", "November"],
  ["12", "December"],
];

/**
 * Get ordinal suffix for a day (1st, 2nd, 3rd, 4th, ...)
 * @param {number} day
 * @returns {string}
 */
function getOrdinal(day) {
  if (day > 3 && day < 21) return day + "th";
  switch (day % 10) {
    case 1: return day + "st";
    case 2: return day + "nd";
    case 3: return day + "rd";
    default: return day + "th";
  }
}

/**
 * Format a date string (YYYY-MM-DD) for display with ordinal day (e.g., "28th May 2026")
 * @param {string} dateStr - ISO date string (YYYY-MM-DD)
 * @returns {string} - Formatted date
 */
function formatDateForDisplay(dateStr) {
  if (!dateStr) return "Not yet computed";
  try {
    const date = new Date(dateStr + "T00:00:00Z"); // Parse as UTC
    const locale = typeof navigator !== "undefined" && navigator.language ? navigator.language : undefined;
    // Get day with ordinal
    const day = date.getUTCDate();
    const dayWithOrdinal = getOrdinal(day);
    // Get month and year in locale
    const month = date.toLocaleString(locale, { month: "long", timeZone: "UTC" });
    const year = date.getUTCFullYear();
    return `${dayWithOrdinal} ${month} ${year}`;
  } catch {
    return "Invalid date";
  }
}

const VenueParams = {
  parking: "Parking",
  food: "Food",
  dogFriendly: "Dog Friendly",
  beerGarden: "Beer Garden",
  outOfTown: "Out Of Town (Cambridge)",
  banned: "Banned",
};

/**
 * @typedef {Object} VenueCheckboxProps
 * @property {string} name
 * @property {string} label
 * @property {string=} label_mod
 * @property {Record<string, unknown>=} venueObject
 * @property {(event: import("react").ChangeEvent<HTMLInputElement>, name: string) => void=} onChange
 */

/** @param {VenueCheckboxProps} props */
function VenueCheckbox({ name, label, label_mod, venueObject, onChange }) {
  const value = Boolean(venueObject && Object.hasOwn(venueObject, name) && venueObject[name]);

  // We can have the same name in multiple filter contexts
  // So multiple labels attached to checkboxes representing different state
  // However a label attaches to any checkbox with the same name
  // So we need a different name on the label/checkbox in those different contexts
  const label_value = `${label_mod || ""}${name}`;
  return (
    <tr>
      <td className="text-center" style={{ width: "3rem" }}>
        <BsForm.Check
          id={label_value}
          type="checkbox"
          name={label_value}
          defaultChecked={value}
          onChange={(event) => {
            onChange && onChange(event, name);
          }}
          aria-label={label}
        />
      </td>
      <td>
        <BsForm.Label htmlFor={label_value} className="mb-0 text-body-emphasis">
          {label}
        </BsForm.Label>
      </td>
    </tr>
  );
}

function getRecurrenceDefaults(venueObject) {
  const recurrence = venueObject?.recurrence || {};
  const hasWeekday = recurrence.weekday !== undefined && recurrence.weekday !== null;
  const hasMonthDay = recurrence.month_day !== undefined && recurrence.month_day !== null;
  const isMonthlyByWeekday = recurrence.frequency === "monthly" && hasWeekday;
  const isYearlyByWeekday = recurrence.frequency === "yearly" && hasWeekday;
  return {
    frequency: recurrence.frequency || "none",
    date: recurrence.date || "",
    interval: recurrence.interval || "1",
    weekday: hasWeekday ? String(recurrence.weekday) : "0",
    nth: recurrence.nth !== undefined && recurrence.nth !== null ? String(recurrence.nth) : "1",
    month:
      recurrence.month !== undefined && recurrence.month !== null ? String(recurrence.month) : "1",
    month_day: hasMonthDay ? String(recurrence.month_day) : "1",
    monthlyMode: isMonthlyByWeekday ? "weekday" : "fixed",
    yearlyMode: isYearlyByWeekday ? "weekday" : "fixed",
  };
}

function createRecurrenceBaseline(venueObject) {
  const defaults = getRecurrenceDefaults(venueObject);
  if (defaults.frequency === "none") {
    return null;
  }
  const recurrence = { frequency: defaults.frequency };
  if (defaults.frequency === "once") {
    if (defaults.date) recurrence.date = defaults.date;
    return recurrence;
  }
  recurrence.interval = Number(defaults.interval);
  if (defaults.frequency === "weekly") {
    recurrence.weekday = Number(defaults.weekday);
    return recurrence;
  }
  if (defaults.frequency === "monthly") {
    if (defaults.monthlyMode === "weekday") {
      recurrence.weekday = Number(defaults.weekday);
      recurrence.nth = Number(defaults.nth);
    } else {
      recurrence.month_day = Number(defaults.month_day);
    }
    return recurrence;
  }
  recurrence.month = Number(defaults.month);
  if (defaults.yearlyMode === "weekday") {
    recurrence.weekday = Number(defaults.weekday);
    recurrence.nth = Number(defaults.nth);
  } else {
    recurrence.month_day = Number(defaults.month_day);
  }
  return recurrence;
}

function createVenueFormBaseline(venue) {
  return {
    name: venue?.name || "",
    venueType: venue?.venueType || "pub",
    website: venue?.website || "",
    map: venue?.map || "",
    address: venue?.address || "",
    locationId: venue?.locationId || "",
    notes: venue?.notes || "",
    image: venue?.image || "",
    parking: Boolean(venue?.parking),
    food: Boolean(venue?.food),
    dogFriendly: Boolean(venue?.dogFriendly),
    beerGarden: Boolean(venue?.beerGarden),
    outOfTown: Boolean(venue?.outOfTown),
    banned: Boolean(venue?.banned),
    recurrence: createRecurrenceBaseline(venue),
  };
}

function buildRecurrenceFromFormData(data) {
  const frequency = data.get("recurrence_frequency") || "none";
  if (frequency === "none") return null;

  const recurrence = { frequency };
  if (frequency === "once") {
    const date = data.get("recurrence_date");
    if (date) recurrence.date = date;
    return recurrence;
  }

  const interval = data.get("recurrence_interval");
  if (interval) recurrence.interval = Number(interval);

  if (frequency === "weekly") {
    const weekday = data.get("recurrence_weekday");
    if (weekday !== null) recurrence.weekday = Number(weekday);
    return recurrence;
  }

  if (frequency === "monthly" || frequency === "yearly") {
    const month = frequency === "yearly" ? data.get("recurrence_month") : null;
    const monthDay = data.get("recurrence_month_day");
    const weekday = data.get("recurrence_weekday");
    const nth = data.get("recurrence_nth");
    if (month !== null) recurrence.month = Number(month);
    if (monthDay !== null) recurrence.month_day = Number(monthDay);
    if (weekday !== null) recurrence.weekday = Number(weekday);
    if (nth !== null) recurrence.nth = Number(nth);
  }
  return recurrence;
}

function getVenueFormValues(form) {
  const data = new FormData(form);
  const venueType = data.get("venueType") || "pub";
  const values = {
    name: data.get("name") || "",
    venueType,
    website: data.get("website") || "",
    map: data.get("map") || "",
    address: data.get("address") || "",
    locationId: data.get("locationId") || "",
    notes: data.get("notes") || "",
    image: data.get("image") || "",
  };

  for (const key of Object.keys(VenueParams)) {
    values[key] = key === "food" && venueType === "restaurant" ? true : Boolean(data.get(key));
  }
  values.recurrence = venueType === "event" ? buildRecurrenceFromFormData(data) : null;
  return values;
}

function areFieldValuesEqual(first, second) {
  return JSON.stringify(first) === JSON.stringify(second);
}

function reconcileVenueSnapshot(snapshot, draftValues, baselineVenue) {
  const snapshotValues = createVenueFormBaseline(snapshot);
  const previousBaseline = createVenueFormBaseline(baselineVenue);
  const nextDraft = { ...snapshot };
  const nextBaseline = { ...snapshot };
  const nextTokens = { ...(snapshot.editTokens || {}) };

  for (const field of Object.keys(snapshotValues)) {
    const draftValue = draftValues[field];
    const isDirty = !areFieldValuesEqual(draftValue, previousBaseline[field]);
    if (!isDirty || areFieldValuesEqual(draftValue, snapshotValues[field])) {
      continue;
    }

    nextDraft[field] = draftValue;
    nextBaseline[field] = previousBaseline[field];
    const apiField = domainVenueApiFieldNames[field] || field;
    if (baselineVenue.editTokens?.[apiField] === undefined) {
      delete nextTokens[apiField];
    } else {
      nextTokens[apiField] = baselineVenue.editTokens[apiField];
    }
  }

  nextBaseline.editTokens = nextTokens;
  nextDraft.editTokens = nextTokens;
  return { draft: nextDraft, baseline: nextBaseline };
}

function RecurrenceFields({ venueObject, venueType, recurrenceFrequency, setRecurrenceFrequency }) {
  const [monthlyMode, setMonthlyMode] = useState(
    getRecurrenceDefaults(venueObject).monthlyMode
  );
  const [yearlyMode, setYearlyMode] = useState(
    getRecurrenceDefaults(venueObject).yearlyMode
  );
  const recurrenceDefaults = getRecurrenceDefaults(venueObject);

  if (venueType !== "event") {
    return null;
  }

  return (
    <Col xs={12}>
      <Card className="border-secondary-subtle">
        <Card.Body>
          <h5 className="mb-2">Event Recurrence</h5>
          <p className="text-body-secondary mb-3">
            Choose a calendar-style recurrence. Only relevant fields are shown.
          </p>

          <Row className="g-3">
            <Col md={4}>
              <BsForm.Group controlId="recurrence_frequency">
                <BsForm.Label>Recurrence Type</BsForm.Label>
                <BsForm.Select
                  name="recurrence_frequency"
                  value={recurrenceFrequency}
                  onChange={(event) => {
                    setRecurrenceFrequency(event.target.value);
                  }}
                >
                  {RecurrenceFrequencies.map((frequency) => {
                    return (
                      <option key={frequency} value={frequency}>
                        {frequency.charAt(0).toUpperCase() + frequency.slice(1)}
                      </option>
                    );
                  })}
                </BsForm.Select>
              </BsForm.Group>
            </Col>

            {recurrenceFrequency === "once" && (
              <Col md={4}>
                <BsForm.Group controlId="recurrence_date">
                  <BsForm.Label>Event Date</BsForm.Label>
                  <BsForm.Control
                    type="date"
                    name="recurrence_date"
                    defaultValue={recurrenceDefaults.date}
                  />
                </BsForm.Group>
              </Col>
            )}

            {recurrenceFrequency === "weekly" && (
              <>
                <Col md={4}>
                  <BsForm.Group controlId="recurrence_weekday">
                    <BsForm.Label>Weekday</BsForm.Label>
                    <BsForm.Select
                      name="recurrence_weekday"
                      defaultValue={recurrenceDefaults.weekday}
                    >
                      {WeekdayOptions.map(([value, label]) => {
                        return (
                          <option key={value} value={value}>
                            {label}
                          </option>
                        );
                      })}
                    </BsForm.Select>
                  </BsForm.Group>
                </Col>
                <Col md={4}>
                  <BsForm.Group controlId="recurrence_interval">
                    <BsForm.Label>Repeat Every (weeks)</BsForm.Label>
                    <BsForm.Control
                      type="number"
                      min="1"
                      step="1"
                      name="recurrence_interval"
                      defaultValue={recurrenceDefaults.interval}
                    />
                  </BsForm.Group>
                </Col>
              </>
            )}

            {recurrenceFrequency === "monthly" && (
              <>
                <Col md={12}>
                  <BsForm.Group>
                    <BsForm.Label>Monthly Pattern</BsForm.Label>
                    <div className="d-flex gap-3">
                      <BsForm.Check
                        type="radio"
                        id="monthly_fixed"
                        name="monthly_mode"
                        label="Fixed day (e.g., 15th of each month)"
                        value="fixed"
                        checked={monthlyMode === "fixed"}
                        onChange={() => setMonthlyMode("fixed")}
                      />
                      <BsForm.Check
                        type="radio"
                        id="monthly_weekday"
                        name="monthly_mode"
                        label="Specific weekday (e.g., last Wednesday)"
                        value="weekday"
                        checked={monthlyMode === "weekday"}
                        onChange={() => setMonthlyMode("weekday")}
                      />
                    </div>
                  </BsForm.Group>
                </Col>

                {monthlyMode === "fixed" && (
                  <Col md={4}>
                    <BsForm.Group controlId="recurrence_month_day">
                      <BsForm.Label>Day of Month</BsForm.Label>
                      <BsForm.Control
                        type="number"
                        min="1"
                        max="31"
                        step="1"
                        name="recurrence_month_day"
                        defaultValue={recurrenceDefaults.month_day}
                      />
                    </BsForm.Group>
                  </Col>
                )}

                {monthlyMode === "weekday" && (
                  <>
                    <Col md={4}>
                      <BsForm.Group controlId="recurrence_weekday">
                        <BsForm.Label>Weekday</BsForm.Label>
                        <BsForm.Select
                          name="recurrence_weekday"
                          defaultValue={recurrenceDefaults.weekday}
                        >
                          {WeekdayOptions.map(([value, label]) => {
                            return (
                              <option key={value} value={value}>
                                {label}
                              </option>
                            );
                          })}
                        </BsForm.Select>
                      </BsForm.Group>
                    </Col>
                    <Col md={4}>
                      <BsForm.Group controlId="recurrence_nth">
                        <BsForm.Label>Which Week</BsForm.Label>
                        <BsForm.Select name="recurrence_nth" defaultValue={recurrenceDefaults.nth}>
                          {MonthlyOrdinalOptions.map(([value, label]) => {
                            return (
                              <option key={value} value={value}>
                                {label}
                              </option>
                            );
                          })}
                        </BsForm.Select>
                      </BsForm.Group>
                    </Col>
                  </>
                )}
              </>
            )}

            {recurrenceFrequency === "yearly" && (
              <>
                <Col md={12}>
                  <BsForm.Group>
                    <BsForm.Label>Yearly Pattern</BsForm.Label>
                    <div className="d-flex gap-3">
                      <BsForm.Check
                        type="radio"
                        id="yearly_fixed"
                        name="yearly_mode"
                        label="Fixed date (e.g., August 23)"
                        value="fixed"
                        checked={yearlyMode === "fixed"}
                        onChange={() => setYearlyMode("fixed")}
                      />
                      <BsForm.Check
                        type="radio"
                        id="yearly_weekday"
                        name="yearly_mode"
                        label="Specific weekday (e.g., last Wednesday in May)"
                        value="weekday"
                        checked={yearlyMode === "weekday"}
                        onChange={() => setYearlyMode("weekday")}
                      />
                    </div>
                  </BsForm.Group>
                </Col>

                <Col md={4}>
                  <BsForm.Group controlId="recurrence_month">
                    <BsForm.Label>Month</BsForm.Label>
                    <BsForm.Select name="recurrence_month" defaultValue={recurrenceDefaults.month}>
                      {YearMonthOptions.map(([value, label]) => {
                        return (
                          <option key={value} value={value}>
                            {label}
                          </option>
                        );
                      })}
                    </BsForm.Select>
                  </BsForm.Group>
                </Col>

                <Col md={4}>
                  <BsForm.Group controlId="recurrence_interval">
                    <BsForm.Label>Repeat Every (years)</BsForm.Label>
                    <BsForm.Control
                      type="number"
                      min="1"
                      step="1"
                      name="recurrence_interval"
                      defaultValue={recurrenceDefaults.interval}
                    />
                  </BsForm.Group>
                </Col>

                {yearlyMode === "fixed" && (
                  <Col md={4}>
                    <BsForm.Group controlId="recurrence_month_day">
                      <BsForm.Label>Day of Month</BsForm.Label>
                      <BsForm.Control
                        type="number"
                        min="1"
                        max="31"
                        step="1"
                        name="recurrence_month_day"
                        defaultValue={recurrenceDefaults.month_day}
                      />
                    </BsForm.Group>
                  </Col>
                )}

                {yearlyMode === "weekday" && (
                  <>
                    <Col md={4}>
                      <BsForm.Group controlId="recurrence_weekday">
                        <BsForm.Label>Weekday</BsForm.Label>
                        <BsForm.Select
                          name="recurrence_weekday"
                          defaultValue={recurrenceDefaults.weekday}
                        >
                          {WeekdayOptions.map(([value, label]) => {
                            return (
                              <option key={value} value={value}>
                                {label}
                              </option>
                            );
                          })}
                        </BsForm.Select>
                      </BsForm.Group>
                    </Col>
                    <Col md={4}>
                      <BsForm.Group controlId="recurrence_nth">
                        <BsForm.Label>Which Week</BsForm.Label>
                        <BsForm.Select name="recurrence_nth" defaultValue={recurrenceDefaults.nth}>
                          {MonthlyOrdinalOptions.map(([value, label]) => {
                            return (
                              <option key={value} value={value}>
                                {label}
                              </option>
                            );
                          })}
                        </BsForm.Select>
                      </BsForm.Group>
                    </Col>
                  </>
                )}
              </>
            )}
          </Row>
          {recurrenceFrequency !== "none" && venueObject?.nextOccurrenceDate && (
            <Row className="g-3 mt-3 border-top pt-3">
              <Col xs={12}>
                <BsForm.Group>
                  <BsForm.Label className="fw-semibold">Next Event</BsForm.Label>
                  <p className="alert alert-info mb-0 py-2 px-3">
                    {formatDateForDisplay(venueObject.nextOccurrenceDate)}
                  </p>
                  <small className="text-body-secondary d-block mt-1">
                    This date is computed by the backend. It will be updated when recurrence settings are saved.
                  </small>
                </BsForm.Group>
              </Col>
            </Row>
          )}        </Card.Body>
      </Card>
    </Col>
  );
}

export function normalizeVenueName(value) {
  return String(value ?? "").normalize("NFKC").trim().toLocaleUpperCase("und").toLocaleLowerCase("und");
}

function VenueForm({ method, venueObject }) {
  const navigate = useNavigate();
  const navigation = useNavigation();
  const actionData = useActionData();
  const formRef = useRef(null);
  const lastSnapshot = useRef(venueObject);
  const latestSnapshot = useRef(venueObject);
  const [venue, setVenue] = useState(venueObject);
  const [venueBaseline, setVenueBaseline] = useState(venueObject);
  const [formKey, setFormKey] = useState(0);
  const [dismissedConflict, setDismissedConflict] = useState(null);
  const [venueType, setVenueType] = useState(venue ? venue.venueType || "pub" : "pub");
  const [locations, setLocations] = useState([]);
  const [historicalLocation, setHistoricalLocation] = useState(null);
  const [nameDraft, setNameDraft] = useState(venueObject?.name || "");
  const [locationDraft, setLocationDraft] = useState(venueObject?.locationId || "");
  const { venues = {} } = useVenuesState();
  const [locationLoading, setLocationLoading] = useState(true);
  const [recurrenceFrequency, setRecurrenceFrequency] = useState(
    venue?.recurrence?.frequency || "none"
  );

  const isSubmitting = navigation.state === "submitting";
  const normalizedVenueName = normalizeVenueName(nameDraft);
  let immediateVenueNameError = "";
  if (nameDraft.trim()) {
    if (normalizedVenueName === "all") {
      immediateVenueNameError = 'The name "all" is reserved.';
    } else if (locationDraft) {
      const duplicate = Object.entries(venues).find(([id, candidate]) =>
        id !== venueObject?.id &&
        candidate?.locationId === locationDraft &&
        normalizeVenueName(candidate?.name) === normalizedVenueName
      );
      if (duplicate) immediateVenueNameError = "A Venue with this name already exists at this Location.";
    }
  }

  useEffect(() => {
    if (!venueObject || venueObject === lastSnapshot.current) {
      return;
    }
    lastSnapshot.current = venueObject;
    latestSnapshot.current = venueObject;
    const draftValues = formRef.current
      ? getVenueFormValues(formRef.current)
      : createVenueFormBaseline(venue);
    const reconciled = reconcileVenueSnapshot(venueObject, draftValues, venueBaseline);
    setVenue(reconciled.draft);
    setVenueBaseline(reconciled.baseline);
    setFormKey((key) => key + 1);
  }, [venueObject, venue, venueBaseline]);

  useEffect(() => {
    const controller = new AbortController();
    setLocationLoading(true);
    requestLastOrders("api/locations", { method: "GET", allowAnonymous: true, signal: controller.signal })
      .then((payload) => {
        setLocations(Array.isArray(payload?.locations) ? payload.locations : []);
      })
      .catch(() => {
        if (!controller.signal.aborted) setLocations([]);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLocationLoading(false);
      });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!locationDraft || locations.some((location) => location.id === locationDraft)) {
      setHistoricalLocation(null);
      return;
    }
    const controller = new AbortController();
    requestLastOrders(`api/locations/${encodeURIComponent(locationDraft)}`, { method: "GET", allowAnonymous: true, signal: controller.signal })
      .then((historical) => {
        if (!controller.signal.aborted && historical?.deleted_at) setHistoricalLocation(historical);
      })
      .catch(() => {
        if (!controller.signal.aborted) setHistoricalLocation(null);
      });
    return () => controller.abort();
  }, [locationDraft, locations]);

  useEffect(() => {
    setVenueType(venue?.venueType || "pub");
    setNameDraft(venue?.name || "");
    setLocationDraft(venue?.locationId || "");
    setRecurrenceFrequency(venue?.recurrence?.frequency || "none");
  }, [venue]);

  function loadCurrentVenue() {
    const currentVenue = actionData?.conflict?.currentVenue;
    if (!currentVenue) {
      return;
    }
    latestSnapshot.current = currentVenue;
    setVenue(currentVenue);
    setVenueBaseline(currentVenue);
    setFormKey((key) => key + 1);
    setDismissedConflict(actionData.conflict);
  }

  function handleFormChange(event) {
    const targetName = event.target.name;
    const field = targetName.startsWith("recurrence_") ? "recurrence" : targetName;
    const snapshot = latestSnapshot.current;
    if (!snapshot || !formRef.current) {
      return;
    }

    const latestValues = createVenueFormBaseline(snapshot);
    if (!Object.hasOwn(latestValues, field)) {
      return;
    }
    const draftValues = createVenueFormBaseline(getVenueFormValues(formRef.current));
    if (!areFieldValuesEqual(draftValues[field], latestValues[field])) {
      return;
    }

    setVenueBaseline((currentBaseline) => {
      const currentValues = createVenueFormBaseline(currentBaseline);
      if (areFieldValuesEqual(currentValues[field], latestValues[field])) {
        return currentBaseline;
      }
      const editTokens = { ...(currentBaseline.editTokens || {}) };
      const apiField = domainVenueApiFieldNames[field] || field;
      const latestToken = snapshot.editTokens?.[apiField];
      if (latestToken === undefined) {
        delete editTokens[apiField];
      } else {
        editTokens[apiField] = latestToken;
      }
      return { ...currentBaseline, [field]: latestValues[field], editTokens };
    });
  }

  function cancelHandler() {
    navigate("..");
  }

  const conflict = actionData?.conflict && dismissedConflict !== actionData.conflict
    ? actionData.conflict
    : null;

  return (
    <>
      {conflict && (
        <div className="alert alert-warning" role="alert">
          <p>{conflict.message || "Some venue fields changed while you were editing."}</p>
          {conflict.fields?.length > 0 && <p>Conflicting fields: {conflict.fields.join(", ")}</p>}
          <Button type="button" variant="secondary" onClick={loadCurrentVenue}>Load current venue</Button>
        </div>
      )}
      {actionData?.saveError && <p className="alert alert-danger" role="alert">{actionData.saveError}</p>}
      <RouterForm ref={formRef} key={formKey} method={method} onChange={handleFormChange}>
        {method === "patch" && venue && (
          <>
            <input type="hidden" name="venue_baseline" value={JSON.stringify(createVenueFormBaseline(venueBaseline))} />
            <input type="hidden" name="edit_tokens" value={JSON.stringify(venueBaseline.editTokens || {})} />
          </>
        )}
        <Card>
          <Card.Body className="text-body">
            <Row className="g-3">
              <Col xs={12}>
                <BsForm.Group controlId="venueType">
                  <BsForm.Label>Venue Type</BsForm.Label>
                  <BsForm.Select
                    name="venueType"
                    value={venueType}
                    onChange={(event) => {
                      setVenueType(event.target.value);
                    }}
                  >
                    {VenueTypes.map((type) => {
                      return (
                        <option key={type} value={type}>
                          {type.charAt(0).toUpperCase() + type.slice(1)}
                        </option>
                      );
                    })}
                  </BsForm.Select>
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="locationId">
                  <BsForm.Label>Location</BsForm.Label>
                  <BsForm.Select
                    name="locationId"
                    required={method === "post"}
                    value={locationDraft}
                    onChange={(event) => setLocationDraft(event.target.value)}
                    disabled={locationLoading}
                  >
                    {method === "patch" && <option value="">Unassigned (legacy)</option>}
                    {historicalLocation && <option value={historicalLocation.id}>{historicalLocation.name} (deleted)</option>}
                    {locations.map((location) => (
                      <option key={location.id} value={location.id}>{location.name}</option>
                    ))}
                  </BsForm.Select>
                </BsForm.Group>
              </Col>

              <Col xs={12} className="d-flex gap-2">
                <Button type="button" variant="secondary" onClick={cancelHandler} disabled={isSubmitting}>
                  Cancel
                </Button>
                <Button type="submit" disabled={isSubmitting || Boolean(immediateVenueNameError) || (method === "post" && !locationDraft)}>
                  {isSubmitting ? "Submitting..." : "Save"}
                </Button>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="name">
                  <BsForm.Label>Name</BsForm.Label>
                  <BsForm.Control
                    type="text"
                    name="name"
                    required
                    value={nameDraft}
                    onChange={(event) => setNameDraft(event.target.value)}
                    isInvalid={Boolean(normalizedVenueName && immediateVenueNameError)}
                  />
                  <BsForm.Control.Feedback type="invalid">{immediateVenueNameError}</BsForm.Control.Feedback>
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="website">
                  <BsForm.Label>Venue Web Site</BsForm.Label>
                  <BsForm.Control
                    type="text"
                    name="website"
                    title="Nice to have the website to show in notification messages"
                    defaultValue={venue ? venue.website : ""}
                  />
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="map">
                  <BsForm.Label>Map</BsForm.Label>
                  <BsForm.Control
                    type="text"
                    name="map"
                    title="Usually a google maps link to include in the notification messages"
                    defaultValue={venue ? venue.map : ""}
                  />
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="address">
                  <BsForm.Label>Address</BsForm.Label>
                  <BsForm.Control
                    as="textarea"
                    rows={3}
                    name="address"
                    title="The address"
                    defaultValue={venue ? venue.address : ""}
                  />
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="notes">
                  <BsForm.Label>Notes</BsForm.Label>
                  <BsForm.Control
                    as="textarea"
                    rows={3}
                    name="notes"
                    title="The notes"
                    defaultValue={venue ? venue.notes : ""}
                  />
                </BsForm.Group>
              </Col>

              <Col xs={12}>
                <BsForm.Group controlId="image">
                  <BsForm.Label>Link to Venue Image</BsForm.Label>
                  <BsForm.Control
                    type="text"
                    name="image"
                    title="Venue Image"
                    defaultValue={venue ? venue.image : ""}
                  />
                </BsForm.Group>
              </Col>

              <RecurrenceFields
                venueObject={venue}
                venueType={venueType}
                recurrenceFrequency={recurrenceFrequency}
                setRecurrenceFrequency={setRecurrenceFrequency}
              />

              <Col xs={12}>
                <h5 className="mb-2">Venue Attributes</h5>
                <Table bordered hover size="sm" responsive className="mb-0 align-middle">
                  <tbody>
                    {Object.entries(VenueParams).map(([key, value]) => {
                      if (venueType === "restaurant" && key === "food") {
                        return null;
                      }

                      return <VenueCheckbox key={key} name={key} label={value} venueObject={venue} />;
                    })}
                  </tbody>
                </Table>
              </Col>
            </Row>
          </Card.Body>
        </Card>
      </RouterForm>
    </>
  );
}

export default VenueForm;
export { VenueParams };
