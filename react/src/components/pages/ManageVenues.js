import { NavLink } from "react-router-dom";
import { useEffect, useState } from "react";
import { Dropdown, Form, Tab, Tabs } from "react-bootstrap";
import styles from "./ManageVenues.module.css";
import { useVenuesState } from "../../hooks/useVenues";
import useRole from "../../hooks/useRole";
import Button from "../UI/Button";
import { deleteVenue } from "../../dbtools/venues";
import { getUserFacingErrorMessage } from "../../permissions";
import { notifyError } from "../../utils/notify";
import { compareVenueNames } from "../../utils/venueSort";
import { DEFAULT_VENUE_TYPE, VENUE_TYPE_OPTIONS, getVenueTypeLabel } from "../../constants/venueTypes";
import { requestLastOrders } from "../../utils/lastOrdersApi";
import ManageLocations from "./ManageLocations";

const ManageVenues = () => {
  const [tab, setTab] = useState("venues");
  const [venueTypeFilter, setVenueTypeFilter] = useState(DEFAULT_VENUE_TYPE);
  const [locations, setLocations] = useState([]);
  const [locationFilter, setLocationFilter] = useState("all");
  const [locationSearch, setLocationSearch] = useState("");
  const [deleteReviews, setDeleteReviews] = useState({});
  const { venues, isLoading, isStale, errorMessage, retry } = useVenuesState();

  useEffect(() => {
    const controller = new AbortController();
    requestLastOrders("api/locations", { method: "GET", allowAnonymous: true, signal: controller.signal })
      .then((payload) => setLocations(Array.isArray(payload?.locations) ? payload.locations : []))
      .catch(() => {
        if (!controller.signal.aborted) setLocations([]);
      });
    return () => controller.abort();
  }, []);

  const canManagePubs = useRole("canManagePubs");
  const locationName = (locationID) => locations.find((location) => location.id === locationID)?.name || (locationID ? "Unavailable Location" : "Unassigned");
  const filteredVenues = Object.entries(venues)
    .filter(([, value]) => {
      if (venueTypeFilter !== "all" && (value.venueType || DEFAULT_VENUE_TYPE) !== venueTypeFilter) return false;
      if (locationFilter !== "all" && (value.locationId || "") !== locationFilter) return false;
      return true;
    })
    .sort(([keyA, valueA], [keyB, valueB]) => {
      const byName = compareVenueNames(valueA?.name, valueB?.name);
      if (byName !== 0) return byName;
      return keyA.localeCompare(keyB, undefined, { sensitivity: "base", numeric: true });
    });

  const filteredGroups = locationFilter === "all"
    ? [...locations.map((location) => ({ id: location.id, name: location.name })), { id: "", name: "Unassigned" }]
    : [{ id: locationFilter, name: locationName(locationFilter) }];

  return (
    <div className="container py-3">
      <Tabs activeKey={tab} onSelect={(next) => setTab(next || "venues")} className="mb-3" role="tablist">
        <Tab eventKey="venues" title="Edit venues" />
        <Tab eventKey="locations" title="Edit locations" />
      </Tabs>

      {tab === "locations" ? <ManageLocations /> : (
        <>
          {canManagePubs && (
            <div className="d-flex flex-wrap align-items-center gap-2 mb-3">
              <NavLink className="btn btn-primary" to="/venues/new">New Venue</NavLink>
            </div>
          )}

          {isLoading && <p role="status">Loading venues...</p>}
          {errorMessage && (
            <div className="alert alert-warning" role="alert">
              <p className="mb-2">{errorMessage}</p>
              <Button type="button" variant="secondary" size="sm" onClick={retry}>Retry</Button>
            </div>
          )}
          {isStale && (
            <p className="alert alert-warning py-2" role="status">
              Showing the last loaded venue list. Updates may be delayed while the connection recovers.
            </p>
          )}

          <div className={`${styles.filterRow} text-body mb-3`}>
            <label htmlFor="location-filter" className="fw-semibold">Filter by location:</label>
            <Dropdown>
              <Dropdown.Toggle variant="outline-secondary" id="location-filter">
                {locationFilter === "all" ? "All" : locationName(locationFilter)}
              </Dropdown.Toggle>
              <Dropdown.Menu>
                <div className="px-2 pb-2">
                  <Form.Control aria-label="Search locations" placeholder="Search locations" value={locationSearch} onChange={(event) => setLocationSearch(event.target.value)} />
                </div>
                <Dropdown.Item as="button" type="button" active={locationFilter === "all"} onClick={() => { setLocationFilter("all"); setLocationSearch(""); }}>All</Dropdown.Item>
                {locations
                  .filter((location) => location.name.toLocaleLowerCase().includes(locationSearch.trim().toLocaleLowerCase()))
                  .map((location) => (
                    <Dropdown.Item as="button" type="button" key={location.id} active={locationFilter === location.id} onClick={() => { setLocationFilter(location.id); setLocationSearch(""); }}>{location.name}</Dropdown.Item>
                  ))}
              </Dropdown.Menu>
            </Dropdown>

            <label htmlFor="venue-type-filter" className="fw-semibold">Filter by venue type:</label>
            <select
              id="venue-type-filter"
              className="form-select w-auto"
              value={venueTypeFilter}
              onChange={(event) => setVenueTypeFilter(event.target.value)}
            >
              {VENUE_TYPE_OPTIONS.map((venueType) => (
                <option key={venueType} value={venueType}>{getVenueTypeLabel(venueType)}</option>
              ))}
            </select>
          </div>

          <div className={styles.groupGrid}>
            {filteredGroups.map((group) => {
              const groupVenues = filteredVenues.filter(([, value]) => (value.locationId || "") === group.id);
              return (
                <section key={group.id} className={styles.group}>
                  <div className={styles.groupHeading}><h2>{group.name}</h2><span>{groupVenues.length}</span></div>
                  {groupVenues.length === 0 ? <p className="small text-body-secondary mb-0">No venues</p> : (
                    <div className="d-flex flex-column gap-2">
                      {groupVenues.map(([key, value]) => {
                        const currentVenue = deleteReviews[key] ?? value;
                        const displayName = currentVenue?.name ?? value.name;
                        return (
                          <div key={key} className="d-flex align-items-center gap-2 flex-wrap">
                            {canManagePubs && (
                              <Button
                                disabled={!canManagePubs}
                                variant="danger"
                                size="sm"
                                onClick={async () => {
                                  try {
                                    await deleteVenue(key, currentVenue?.deleteToken);
                                    setDeleteReviews((reviews) => {
                                      const nextReviews = { ...reviews };
                                      delete nextReviews[key];
                                      return nextReviews;
                                    });
                                  } catch (error) {
                                    if (error?.code === "precondition_failed" && error.currentVenue?.id === key) {
                                      setDeleteReviews((reviews) => ({ ...reviews, [key]: error.currentVenue }));
                                      return;
                                    }
                                    notifyError(getUserFacingErrorMessage(error, "Unable to delete this venue."));
                                  }
                                }}
                              >
                                {deleteReviews[key] ? "Delete reviewed venue" : "Delete"}
                              </Button>
                            )}
                            {canManagePubs ? (
                              <NavLink className="link-primary link-underline-opacity-0 link-underline-opacity-100-hover fw-medium" to={`/venues/${key}`}>
                                {displayName}
                              </NavLink>
                            ) : <span className="text-body">{displayName}</span>}
                            {deleteReviews[key] && (
                              <div className="alert alert-warning w-100 mb-0" role="alert">
                                <p className="mb-1">This venue changed after it was loaded. Review the current details before choosing Delete reviewed venue.</p>
                                <p className="mb-0">
                                  <strong>{displayName}</strong>
                                  {currentVenue.venueType && ` (${currentVenue.venueType})`}
                                  {currentVenue.address && `, ${currentVenue.address}`}
                                  {currentVenue.notes && `. ${currentVenue.notes}`}
                                </p>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                </section>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
};

export default ManageVenues;
