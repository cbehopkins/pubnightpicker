// @ts-check

import { useCallback, useEffect, useState } from "react";
import { useSelector } from "react-redux";
import { Modal } from "react-bootstrap";
import PollVote from "./PollVote";
import VenueOptions from "./VenueOptions";
import VenueFilter, { antiVenueParams } from "./VenueFilter";
import Button from "./Button";
import AutopopulateButton from "./AutopopulateButton";
import styles from "./ActivePoll.module.css";
import useRole from "../../hooks/useRole";
import useOnlineStatus from "../../hooks/useOnlineStatus";
import useAutopopulateAction from "../../hooks/useAutopopulateAction";
import { addVenueToMeet, deleteMeet, removeVenueFromMeet } from "../../dbtools/polls";
import { usePollRows } from "../../hooks/usePollRows";
import { DEFAULT_VENUE_TYPE, VENUE_TYPE_OPTIONS, getVenueTypeLabel } from "../../constants/venueTypes";
import { getUserFacingErrorMessage } from "../../permissions";
import { notifyError } from "../../utils/notify";
import MeetChatModal from "../pages/MeetChatModal";
import { useVenueDiscovery } from "../../hooks/useVenueDiscovery";
import { requestLastOrders } from "../../utils/lastOrdersApi";

/** @typedef {"all" | "pub" | "restaurant" | "event"} VenueType */

/** @typedef {{ name?: string, venueType?: string, [key: string]: unknown }} VenueParametersEntry */
/** @typedef {Record<string, VenueParametersEntry | undefined>} VenueParametersMap */
/** @typedef {Record<string, boolean>} FilterMap */
/** @typedef {{ venues?: Record<string, unknown>, date?: string }} MeetData */

/**
 * @param {FilterMap} anObject
 * @returns {boolean}
 */
function anyEntryTrue(anObject) {
    for (const [, value] of Object.entries(anObject)) {
        if (value) {
            return true;
        }
        return false;
    }

    return false;
}

/**
 * @param {VenueParametersMap} venues
 * @param {Record<string, unknown> | null | undefined} currentVenues
 * @param {FilterMap} venueFilters
 * @param {FilterMap} venueAntiFilters
 * @param {string} venueTypeFilter
 * @returns {VenueParametersMap}
 */
function filterVenueList(venues, currentVenues, venueFilters, venueAntiFilters, venueTypeFilter) {
    const allAvailableVenues = new Set(Object.keys(venues || {}));
    const currentlySelectedVenues = new Set(Object.keys(currentVenues || {}));
    const availableVenues = [...allAvailableVenues].filter((venueId) => {
        if (currentlySelectedVenues.has(venueId)) {
            return false;
        }

        if (venueTypeFilter !== "all") {
            const venueType = venues[venueId]?.venueType || DEFAULT_VENUE_TYPE;
            if (venueType !== venueTypeFilter) {
                return false;
            }
        }

        const venueParams = venues[venueId] || {};
        for (const [key, value] of Object.entries(venueFilters)) {
            if (value) {
                if (!(Object.hasOwn(venueParams, key) && venueParams[key])) {
                    return false;
                }
            }
        }

        if (!anyEntryTrue(venueAntiFilters)) {
            return true;
        }

        for (const [key, value] of Object.entries(venueAntiFilters)) {
            if (value) {
                if (Object.hasOwn(venueParams, key) && venueParams[key]) {
                    return false;
                }
            }
        }

        return true;
    });

    const filteredVenues = availableVenues.reduce((object, key) => {
        object[key] = venues[key];
        return object;
    }, /** @type {VenueParametersMap} */({}));

    return filteredVenues;
}

/**
 * @param {{
 *  poll_id: string,
 *  venues: VenueParametersMap,
 *  poll_data: MeetData,
 *  on_complete: (venueId: string, venueName: string, pollId: string) => void,
 *  mobile?: boolean,
 * }} props
 */
function ActivePoll({ poll_id, venues, poll_data, on_complete, mobile }) {
    const groupId = useSelector(
        /** @param {import("../../store").RootState} state */
        (state) => state.group.groupId,
    );
    const canDeletePoll = useRole("canCreatePoll");
    const canAddVenue = useRole("canAddPubToPoll");
    const canCompletePoll = useRole("canCompletePoll");
    const canChat = useRole("canChat");
    const { isOnline } = useOnlineStatus();
    const [isChatOpen, setIsChatOpen] = useState(false);
    const [isAddVenueOpen, setIsAddVenueOpen] = useState(false);
    const [mode, setMode] = useState("vote");
    const activeMode = (mode === "edit" && !canAddVenue) || (mode === "complete" && !canCompletePoll) ? "vote" : mode;

    /** @type {[FilterMap, import("react").Dispatch<import("react").SetStateAction<FilterMap>>]} */
    const [venueFilters, setVenueFilters] = useState({});
    /** @type {[FilterMap, import("react").Dispatch<import("react").SetStateAction<FilterMap>>]} */
    const [venueAntiFilters, setVenueAntiFilters] = useState({});
    /** @type {[VenueType, import("react").Dispatch<import("react").SetStateAction<VenueType>>]} */
    const [venueTypeFilter, setVenueTypeFilter] = useState("all");
    const [locations, setLocations] = useState([]);
    const [locationFilter, setLocationFilter] = useState("all");

    useEffect(() => {
        if (!isAddVenueOpen || activeMode !== "edit") return;
        const controller = new AbortController();
        Promise.all([
            requestLastOrders("api/locations", { method: "GET", allowAnonymous: true, signal: controller.signal }),
            groupId ? requestLastOrders(`api/groups/${encodeURIComponent(groupId)}/default-location`, { method: "GET", allowAnonymous: true, signal: controller.signal }) : Promise.resolve({ location_id: null }),
        ]).then(([locationsPayload, defaultPayload]) => {
            if (controller.signal.aborted) return;
            const activeLocations = Array.isArray(locationsPayload?.locations) ? locationsPayload.locations : [];
            setLocations(activeLocations);
            const defaultLocationID = typeof defaultPayload?.location_id === "string" ? defaultPayload.location_id : null;
            setLocationFilter(defaultLocationID && activeLocations.some((location) => location.id === defaultLocationID) ? defaultLocationID : "all");
        }).catch(() => {
            if (!controller.signal.aborted) {
                setLocations([]);
                setLocationFilter("all");
            }
        });
        return () => controller.abort();
    }, [isAddVenueOpen, activeMode, groupId]);

    const [selectedVenue, setSelectedVenue] = useState("");
    const [manualAddWarning, setManualAddWarning] = useState("");
    const venueDiscovery = useVenueDiscovery({
        enabled: isAddVenueOpen && activeMode === "edit",
        venueType: venueTypeFilter,
        locationId: locationFilter,
        excludeIds: Object.keys(poll_data.venues || {}),
        loadAll: true,
    });
    const filteredVenueOptions = filterVenueList(
        Object.fromEntries(venueDiscovery.options.map((venue) => [venue.id, venue])),
        poll_data.venues,
        venueFilters,
        venueAntiFilters,
        venueTypeFilter,
    );
    const closeAddVenue = useCallback(() => {
        setIsAddVenueOpen(false);
        setSelectedVenue("");
        setVenueFilters({});
        setVenueAntiFilters({});
        setVenueTypeFilter("all");
        setLocationFilter("all");
    }, []);
    /** @type {(event: import("react").ChangeEvent<HTMLSelectElement>) => void} */
    const selectVenueHandler = useCallback(
        (event) => {
            event.preventDefault();
            setSelectedVenue(event.target.value);
            setManualAddWarning("");
        },
        [setSelectedVenue, setManualAddWarning]
    );

    /** @type {(event: import("react").MouseEvent<HTMLButtonElement>) => Promise<void>} */
    const addNewVenueToPoll = useCallback(
        async (event) => {
            event.preventDefault();
            if (!Object.hasOwn(filteredVenueOptions, selectedVenue)) return;
            try {
                await addVenueToMeet(selectedVenue, poll_id);
                closeAddVenue();
                if (filteredVenueOptions[selectedVenue]?.banned) {
                    const selectedVenueName = filteredVenueOptions[selectedVenue]?.name || "Selected venue";
                    setManualAddWarning(`${selectedVenueName} is marked as banned. Please only keep it in the poll if you really need to.`);
                    return;
                }

                setManualAddWarning("");
            } catch (error) {
                notifyError(getUserFacingErrorMessage(error, "Unable to add the venue to this poll."));
            }
        },
        [selectedVenue, poll_id, closeAddVenue, filteredVenueOptions]
    );

    const { handleAutopopulate, isLoading: isAutopopulateLoading } = useAutopopulateAction(poll_id);

    /** @type {(event: import("react").MouseEvent<HTMLButtonElement>) => Promise<void>} */
    const deletePollHandler = useCallback(
        async (event) => {
            event.preventDefault();
            try {
                await deleteMeet(poll_id);
            } catch (error) {
                notifyError(getUserFacingErrorMessage(error, "Unable to delete this poll."));
            }
        },
        [poll_id]
    );

    const pollRows = usePollRows(poll_data, venues).filter(([, venueId]) => venueId !== "any");

    /** @param {string} venueId */
    const removeVenueHandler = async (venueId) => {
        try {
            await removeVenueFromMeet(poll_id, venueId);
        } catch (error) {
            notifyError(getUserFacingErrorMessage(error, "Unable to remove the venue from this poll."));
        }
    };

    const styleToUse = mobile ? styles.poll_mobile : styles.poll;

    return (
        <>
            <div className={styleToUse}>
                <div className="d-flex align-items-center justify-content-between gap-2 mb-2">
                    <h2 className="mb-0">{poll_data.date}</h2>
                    {canChat && (
                        <Button
                            type="button"
                            variant="outline-secondary"
                            className="btn-sm"
                            onClick={() => setIsChatOpen(true)}
                        >
                            Meet Chat
                        </Button>
                    )}
                </div>
                {canDeletePoll && !canAddVenue && (
                    <Button type="button" variant="danger" onClick={deletePollHandler} disabled={!isOnline} title={isOnline ? "Delete this entire poll and all associated voting data" : "Unavailable offline"}>Delete Poll</Button>
                )}
                {(canAddVenue || canCompletePoll) && (
                    <div className={styles.tabs} role="tablist" aria-label={`Poll modes for ${poll_data.date}`}>
                        <button type="button" role="tab" aria-selected={activeMode === "vote"} onClick={() => setMode("vote")}>Vote</button>
                        {canAddVenue && <button type="button" role="tab" aria-selected={activeMode === "edit"} onClick={() => setMode("edit")}>Edit venues</button>}
                        {canCompletePoll && <button type="button" role="tab" aria-selected={activeMode === "complete"} onClick={() => setMode("complete")}>Complete poll</button>}
                    </div>
                )}
                {activeMode === "edit" && <div>
                    <ul className={styles.editVenues}>
                        {pollRows.map(([name, venueId]) => <li key={venueId}><span>{name}</span><button type="button" className={styles.removeVenue} aria-label={`Remove ${name}`} title={`Remove ${name}`} onClick={() => removeVenueHandler(venueId)}>&#215;</button></li>)}
                        {canAddVenue && <li className={styles.addVenueRow}><button type="button" onClick={() => setIsAddVenueOpen(true)}><span aria-hidden="true">+</span> Add venue</button></li>}
                    </ul>
                    {manualAddWarning && <div className="alert alert-warning mt-2 py-2" role="alert">{manualAddWarning}</div>}
                    <div className={styles.editActions}>
                        {canAddVenue && <AutopopulateButton
                            isLoading={isAutopopulateLoading}
                            isEnabled={true}
                            onAutopopulate={handleAutopopulate}
                        />}
                        {canDeletePoll && (
                            <Button
                                type="button"
                                variant="danger"
                                onClick={deletePollHandler}
                                title={isOnline ? "Delete this entire poll and all associated voting data" : "Unavailable offline"}
                                disabled={!isOnline}
                            >
                                Delete Poll
                            </Button>
                        )}
                    </div>
                </div>}
                {activeMode !== "edit" && <PollVote
                    poll_data={poll_data}
                    poll_id={poll_id}
                    venues={venues}
                    on_complete={on_complete}
                    mode={activeMode === "complete" ? "complete" : "vote"}
                />}
            </div>

            <Modal show={isAddVenueOpen && activeMode === "edit"} onHide={closeAddVenue} centered aria-labelledby={`add-venue-title-${poll_id}`}>
                <Modal.Header closeButton><Modal.Title id={`add-venue-title-${poll_id}`}>Add a venue</Modal.Title></Modal.Header>
                <Modal.Body>
                    <VenueFilter title="Filter venue list to contain only items that have:" setVenueFilters={setVenueFilters} />
                    <VenueFilter title="Filter venue list to contain only items that do not have:" setVenueFilters={setVenueAntiFilters} venueParams={antiVenueParams} />
                    <div className={styles.filterRow}>
                        <label htmlFor={`location-filter-${poll_id}`}>Filter by location:</label>
                        <select id={`location-filter-${poll_id}`} value={locationFilter} onChange={(event) => setLocationFilter(event.target.value)}>
                            <option value="all">All</option>
                            {locations.map((location) => <option key={location.id} value={location.id}>{location.name}</option>)}
                        </select>
                    </div>
                    <div className={styles.filterRow}>
                        <label htmlFor={`venue-type-filter-${poll_id}`}>Filter by venue type:</label>
                        <select id={`venue-type-filter-${poll_id}`} value={venueTypeFilter} onChange={(event) => setVenueTypeFilter(/** @type {VenueType} */(event.target.value))}>
                            {VENUE_TYPE_OPTIONS.map((venueType) => <option key={venueType} value={venueType}>{getVenueTypeLabel(venueType)}</option>)}
                        </select>
                    </div>
                    {venueDiscovery.errorMessage && <div className="alert alert-warning py-2" role="alert">{venueDiscovery.errorMessage} <Button type="button" variant="outline-secondary" className="btn-sm ms-2" onClick={venueDiscovery.retry}>Retry</Button></div>}
                    {venueDiscovery.isLoading && <p role="status">Loading Venues...</p>}
                    <label>Venue <VenueOptions venues={filteredVenueOptions} selectVenueHandler={selectVenueHandler} /></label>
                </Modal.Body>
                <Modal.Footer><Button type="button" variant="secondary" onClick={closeAddVenue}>Cancel</Button><Button type="button" onClick={addNewVenueToPoll} disabled={!Object.hasOwn(filteredVenueOptions, selectedVenue)}>Add venue</Button></Modal.Footer>
            </Modal>
            {isChatOpen && (
                <MeetChatModal meetId={poll_id} onClose={() => setIsChatOpen(false)} />
            )}
        </>
    );
}

export default ActivePoll;
