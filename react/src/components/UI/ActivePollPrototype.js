import { useEffect, useState } from "react";
import { Modal, Overlay, Popover } from "react-bootstrap";
import { useSelector } from "react-redux";
import { useSearchParams } from "react-router-dom";
import useRole from "../../hooks/useRole";
import useVotes from "../../hooks/useVotes";
import useAttendance from "../../hooks/useAttendance";
import useUserPrivateData from "../../hooks/useUserPrivateData";
import { usePollRows } from "../../hooks/usePollRows";
import CompletePollModal from "../pages/CompletePollModal";
import { createCompletingPollState, getDefaultRestaurantTime } from "../../utils/venueSelection";
import { normalizeArrivalTime } from "../../utils/arrivalTime";
import styles from "./ActivePollPrototype.module.css";

const variants = ["list", "cards", "table"];
const variantNames = { list: "The ballot", cards: "Venue cards", table: "Side-by-side" };

export function PrototypeSwitcher() {
  const [params, setParams] = useSearchParams();
  const variant = variants.includes(params.get("variant")) ? params.get("variant") : "list";
  const move = (direction) => {
    const next = new URLSearchParams(params);
    next.set("variant", variants[(variants.indexOf(variant) + direction + variants.length) % variants.length]);
    setParams(next, { replace: true });
  };

  useEffect(() => {
    const onKey = (event) => {
      if (event.target instanceof HTMLElement && (event.target.closest("input, textarea, select, [contenteditable=true]") || event.target.closest("[role=dialog]"))) return;
      if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        event.preventDefault();
        move(event.key === "ArrowLeft" ? -1 : 1);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  return <div className={styles.switcher} aria-label="Prototype variants">
    <button type="button" onClick={() => move(-1)} aria-label="Previous variant" title="Previous variant">&#8592;</button>
    <span>Prototype: {variantNames[variant]}</span>
    <button type="button" onClick={() => move(1)} aria-label="Next variant" title="Next variant">&#8594;</button>
    <select aria-label="Prototype data and permissions" value={params.get("sample") || "live"} onChange={(event) => {
      const next = new URLSearchParams(params);
      if (event.target.value === "live") next.delete("sample");
      else next.set("sample", event.target.value);
      if ((event.target.value === "live") !== !params.has("sample")) {
        window.location.assign(`${window.location.pathname}?${next}`);
        return;
      }
      setParams(next, { replace: true });
    }}><option value="live">Live data</option><option value="guest">Sample: guest</option><option value="voter">Sample: voter</option><option value="editor">Sample: editor</option><option value="coordinator">Sample: coordinator</option></select>
  </div>;
}

export default function ActivePollPrototype({ poll_id, poll_data, venues, sample = false }) {
  const [params] = useSearchParams();
  const variant = variants.includes(params.get("variant")) ? params.get("variant") : "list";
  const actualUserId = useSelector((state) => /** @type {import("../../store").RootState} */ (state).auth?.uid || "");
  const votePermission = useRole("canVote");
  const editPermission = useRole("canAddPubToPoll");
  const completePermission = useRole("canCompletePoll");
  const voterPermission = useRole("canShowVoters");
  const sampleRole = params.get("sample");
  const userId = sample ? (sampleRole === "guest" ? "" : "preview") : actualUserId;
  const canVote = sample ? Boolean(userId) : votePermission && Boolean(userId);
  const canEdit = sample ? ["editor", "coordinator"].includes(sampleRole) : editPermission;
  const canComplete = sample ? sampleRole === "coordinator" : completePermission;
  const canShowVoters = sample ? sampleRole !== "guest" : voterPermission;
  const liveVotes = useVotes(poll_id, actualUserId, !sample && Boolean(actualUserId));
  const liveAttendance = useAttendance(poll_id, !sample && Boolean(actualUserId));
  const privateData = useUserPrivateData(sample ? null : actualUserId || null);
  const defaultEta = normalizeArrivalTime(privateData?.defaultArrivalTime);
  const voteState = sample ? { optionsById: { any: { total: 2, voters: [] }, anchor: { total: 4, voters: [{ name: "Alex" }, { name: "Sam" }] }, swan: { total: 2, voters: [{ name: "Jo" }] }, mill: { total: 1, voters: [] } }, selectedOptionIds: [], errorMessage: "" } : liveVotes;
  const attendanceState = sample ? { attendance: {}, errorMessage: "" } : liveAttendance;
  const originalRows = usePollRows(poll_data, venues);
  const [mode, setMode] = useState("vote");
  const [removed, setRemoved] = useState([]);
  const [added, setAdded] = useState([]);
  const [votes, setVotes] = useState({});
  const [attendance, setAttendance] = useState({});
  const [etaByVenue, setEtaByVenue] = useState({});
  const [etaEditor, setEtaEditor] = useState(null);
  const [etaDraft, setEtaDraft] = useState("");
  const [showAdd, setShowAdd] = useState(false);
  const [search, setSearch] = useState("");
  const [type, setType] = useState("all");
  const [food, setFood] = useState(false);
  const [parking, setParking] = useState(false);
  const [garden, setGarden] = useState(false);
  const [dogFriendly, setDogFriendly] = useState(false);
  const [excludeOutOfTown, setExcludeOutOfTown] = useState(false);
  const [completion, setCompletion] = useState(null);
  const [restaurant, setRestaurant] = useState("");
  const [restaurantTime, setRestaurantTime] = useState("18:30");
  const [voterDetails, setVoterDetails] = useState(null);

  const rows = [...originalRows.filter(([, id]) => id !== "any" && !removed.includes(id)), ...added.map((id) => [venues[id]?.name || "Unknown venue", id])];
  const currentIds = new Set(rows.map(([, id]) => id));
  const available = Object.entries(venues).filter(([id, venue]) => !currentIds.has(id) && venue &&
    (venue.name || "").toLowerCase().includes(search.toLowerCase()) &&
    (type === "all" || (venue.venueType || "pub") === type) && (!food || venue.food) &&
    (!parking || venue.parking) && (!garden || venue.beerGarden) && (!dogFriendly || venue.dogFriendly) && (!excludeOutOfTown || !venue.outOfTown));
  const effectiveMode = mode === "edit" && !canEdit || mode === "complete" && !canComplete ? "vote" : mode;
  const optionSelected = (id) => votes[id] ?? voteState.selectedOptionIds.includes(id);
  const displayedSelection = (id) => optionSelected(id) || (id !== "any" && optionSelected("any"));
  const explicitAttendance = (id) => attendance[id] ?? (attendanceState.attendance[id]?.canCome?.includes(userId) ? "yes" : attendanceState.attendance[id]?.cannotCome?.includes(userId) ? "no" : undefined);
  const getAttendance = (id) => explicitAttendance(id) ?? (id !== "any" ? explicitAttendance("any") : undefined) ?? "";
  const getEta = (id) => etaByVenue[id] ?? attendanceState.attendance[id]?.eta?.[userId] ?? "";
  const toggleVote = (id) => setVotes((previous) => {
    if (id !== "any" && optionSelected("any")) {
      return { ...previous, ...Object.fromEntries(rows.map(([, venueId]) => [venueId, venueId !== id])), any: false };
    }
    return { ...previous, [id]: !optionSelected(id) };
  });
  const setResponse = (id, value) => setAttendance((previous) => ({ ...previous, [id]: getAttendance(id) === value ? "" : value }));
  const openEta = (event, id, name) => {
    setEtaDraft(getEta(id) || defaultEta);
    setEtaEditor({ id, name, target: event.currentTarget });
  };
  const saveEta = (value) => {
    if (!etaEditor) return;
    setEtaByVenue((previous) => ({ ...previous, [etaEditor.id]: value }));
    setEtaEditor(null);
  };
  const count = (id) => Math.max(0, (voteState.optionsById[id]?.total || 0) + (votes[id] === undefined ? 0 : Number(votes[id]) - Number(voteState.selectedOptionIds.includes(id))));
  const remove = (id) => {
    setAdded((previous) => previous.filter((entry) => entry !== id));
    if (originalRows.some(([, entry]) => entry === id)) setRemoved((previous) => [...previous, id]);
  };
  const add = (id) => {
    if (removed.includes(id)) setRemoved((previous) => previous.filter((entry) => entry !== id));
    else setAdded((previous) => [...previous, id]);
    setShowAdd(false);
  };
  const startCompletion = (id, name) => {
    const state = createCompletingPollState(id, name, poll_id, { ...poll_data, venues: Object.fromEntries(rows.map(([, venueId]) => [venueId, true])) }, venues);
    setRestaurant(state.restaurantId);
    setRestaurantTime(state.restaurantTime);
    setCompletion(state);
  };

  const voteControl = (id, name) => <button type="button" className={`${styles.voteButton} ${displayedSelection(id) ? styles.voted : ""}`} aria-pressed={displayedSelection(id)} aria-label={`${displayedSelection(id) ? "Remove vote for" : "Vote for"} ${name}`} title={displayedSelection(id) ? "Remove vote" : "Vote"} onClick={() => toggleVote(id)}><span aria-hidden="true">&#10003;</span></button>;
  const responseControl = (id, name) => <div className={styles.attendanceControls} aria-label={`Attendance for ${name}`}>
    <div className={styles.responses}>
      <button type="button" className={getAttendance(id) === "yes" ? styles.attending : ""} aria-pressed={getAttendance(id) === "yes"} onClick={() => setResponse(id, "yes")}>Going</button>
      <button type="button" className={getAttendance(id) === "no" ? styles.notAttending : ""} aria-pressed={getAttendance(id) === "no"} onClick={() => setResponse(id, "no")}>Can't go</button>
    </div>
    <div className={styles.etaSlot}>{id !== "any" && getAttendance(id) === "yes" && <><button type="button" className={styles.etaButton} aria-label={`${getEta(id) ? "Edit" : "Add"} ETA for ${name}`} title={`${getEta(id) ? "Edit" : "Add"} ETA`} aria-expanded={etaEditor?.id === id} onClick={(event) => openEta(event, id, name)}>&#x23f1;&#xfe0e;</button>{getEta(id) && <span className={styles.etaTime}>{getEta(id)}</span>}</>}</div>
  </div>;
  const rowAction = (id, name) => effectiveMode === "edit" ? <button className={styles.remove} type="button" title={`Remove ${name}`} aria-label={`Remove ${name}`} onClick={() => remove(id)}>&#215;</button> : effectiveMode === "complete" ? <button type="button" className={styles.choose} aria-label={`Choose ${name}`} onClick={() => startCompletion(id, name)}>Choose <span aria-hidden="true">&#8594;</span></button> : canVote ? voteControl(id, name) : null;
  const venueName = (id, name) => {
    if (effectiveMode === "complete") return <button type="button" className={styles.venueNameButton} onClick={() => startCompletion(id, name)}>{name}</button>;
    const website = venues[id]?.website?.trim();
    if (effectiveMode !== "vote" || !website) return name;
    const href = /^https?:\/\//i.test(website) ? website : `https://${website}`;
    return <a className={styles.venueWebsite} href={href} target="_blank" rel="noopener noreferrer">{name}<span className="visually-hidden"> (opens in a new tab)</span></a>;
  };
  const voteInfo = (id, name) => {
    const voters = canShowVoters ? [...(voteState.optionsById[id]?.voters || [])] : [];
    if (canShowVoters && votes[id] === true && !voteState.selectedOptionIds.includes(id)) voters.push({ name: "You" });
    const showDetails = canShowVoters && count(id) > 0;
    const label = `${count(id)} ${count(id) === 1 ? "vote" : "votes"}`;
    return <div className={styles.voteInfo}>
      {showDetails && <button className={styles.voterButton} type="button" onClick={() => setVoterDetails({ name, voters, otherVotes: Math.max(0, count(id) - voters.length) })} aria-label={`Show voters for ${name}, ${label}`}>{label}</button>}
      <span className={showDetails ? styles.voteCount : ""}><strong>{count(id)}</strong> {count(id) === 1 ? "vote" : "votes"}</span>
      {voters.length > 0 && <span className={styles.voterNames}> · {voters.map((person) => person.name || "Member").join(", ")}</span>}
    </div>;
  };

  return <section className={`${styles.poll} ${styles[variant]}`}>
    <header className={styles.header}><div><div className={styles.eyebrow}>OPEN MEET</div><h2>{poll_data.date}</h2></div><span className={styles.venueCount}>{rows.length} {rows.length === 1 ? "venue" : "venues"}</span></header>
    {(canEdit || canComplete) && <div className={styles.tabs} role="tablist" aria-label={`Poll modes for ${poll_data.date}`}>
      <button type="button" role="tab" aria-selected={effectiveMode === "vote"} onClick={() => setMode("vote")}>Vote</button>
      {canEdit && <button type="button" role="tab" aria-selected={effectiveMode === "edit"} onClick={() => setMode("edit")}>Edit venues</button>}
      {canComplete && <button type="button" role="tab" aria-selected={effectiveMode === "complete"} onClick={() => setMode("complete")}>Complete poll</button>}
    </div>}
    {effectiveMode === "vote" && variant !== "table" && <div className={styles.globalAttendance}><div><strong>Any venue</strong>{voteInfo("any", "any venue")}<span>For the Meet, regardless of venue</span></div>{canVote && <div className={styles.venueActions}>{responseControl("any", "the Meet")}{voteControl("any", "any venue")}</div>}</div>}
    {effectiveMode === "complete" && <p className={styles.modeHeading}>Choose the venue for this Meet</p>}
    {effectiveMode === "edit" && <p className={styles.modeHeading}>Venues on the ballot</p>}
    {variant === "table" ? <div className={styles.tableWrap}><table className={`${styles.table} ${effectiveMode === "vote" ? styles.ballotTable : ""} ${canVote ? styles.hasVoteControls : ""}`}><thead><tr><th>Venue</th><th>Votes</th>{effectiveMode === "vote" && canVote ? <th>Attendance</th> : effectiveMode !== "vote" ? <th><span className="visually-hidden">Action</span></th> : null}</tr></thead><tbody>
      {effectiveMode === "vote" && <tr className={styles.anyRow}><th scope="row"><div className={styles.tableVenue}>{canVote && voteControl("any", "any venue")}<span>Any venue<small>Regardless of venue</small></span></div></th><td className={styles.tableVotes}>{voteInfo("any", "any venue")}</td>{canVote && <td className={styles.tableAttendance}>{responseControl("any", "the Meet")}</td>}</tr>}
      {rows.map(([name, id]) => <tr key={id}><th scope="row"><div className={styles.tableVenue}>{effectiveMode === "vote" && canVote && voteControl(id, name)}<span>{venueName(id, name)}<small>{venues[id]?.venueType || "pub"}</small></span></div></th><td className={styles.tableVotes}>{voteInfo(id, name)}</td>{effectiveMode === "vote" && canVote ? <td className={styles.tableAttendance}>{responseControl(id, name)}</td> : effectiveMode !== "vote" ? <td>{rowAction(id, name)}</td> : null}</tr>)}
    </tbody></table></div> : <div className={styles.venueList}>{rows.map(([name, id]) => <div className={styles.venue} key={id}><div className={styles.venueMain}><span className={styles.venueType}>{venues[id]?.venueType || "pub"}</span><strong>{venueName(id, name)}</strong>{voteInfo(id, name)}</div><div className={styles.venueActions}>{effectiveMode === "vote" && canVote && responseControl(id, name)}{rowAction(id, name)}</div></div>)}</div>}
    {rows.length === 0 && <p className={styles.empty}>No venues on this ballot.</p>}
    {effectiveMode === "edit" && <button type="button" className={styles.addButton} onClick={() => setShowAdd(true)}><span aria-hidden="true">+</span> Add venue</button>}
    {(voteState.errorMessage || attendanceState.errorMessage) && <p className={styles.error}>Some poll information is unavailable.</p>}
    <details className={styles.debug}><summary>Prototype state</summary><pre>{JSON.stringify({ mode: effectiveMode, defaultEta, anyVenueVote: optionSelected("any"), venues: rows.map(([name, id]) => ({ id, name, votes: count(id), selected: optionSelected(id), displayedSelected: displayedSelection(id), attendance: getAttendance(id), eta: getEta(id) })), overallAttendance: getAttendance("any") }, null, 2)}</pre></details>
    <Overlay show={Boolean(etaEditor)} target={etaEditor?.target} placement="bottom-end" popperConfig={{ strategy: "fixed", modifiers: [{ name: "preventOverflow", options: { boundary: "viewport", padding: 8 } }] }} rootClose onHide={() => setEtaEditor(null)} container={document.body} transition={false}>
      <Popover id={`prototype-eta-${poll_id}`} role="dialog" aria-label={`ETA for ${etaEditor?.name}`}><Popover.Header as="h3">ETA for {etaEditor?.name}</Popover.Header><Popover.Body><form onSubmit={(event) => { event.preventDefault(); if (etaDraft) saveEta(etaDraft); }}><label className={styles.etaLabel}>Arrival time<input type="time" className="form-control form-control-sm" value={etaDraft} onChange={(event) => setEtaDraft(event.target.value)} autoFocus required /></label><div className={styles.etaActions}><button type="submit" className="btn btn-sm btn-success">Save</button>{etaEditor && getEta(etaEditor.id) && <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => saveEta("")}>Clear</button>}<button type="button" className="btn btn-sm btn-link" onClick={() => setEtaEditor(null)}>Cancel</button></div></form></Popover.Body></Popover>
    </Overlay>
    <Modal show={showAdd} onHide={() => setShowAdd(false)} centered><Modal.Header closeButton><Modal.Title>Add a venue</Modal.Title></Modal.Header><Modal.Body><div className={styles.filters}><label>Search<input className="form-control" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Venue name" /></label><label>Type<select className="form-select" value={type} onChange={(event) => setType(event.target.value)}><option value="all">All types</option><option value="pub">Pub</option><option value="restaurant">Restaurant</option><option value="event">Event</option></select></label><div className={styles.checkFilters}><label><input type="checkbox" checked={food} onChange={(event) => setFood(event.target.checked)} /> Food</label><label><input type="checkbox" checked={parking} onChange={(event) => setParking(event.target.checked)} /> Parking</label><label><input type="checkbox" checked={garden} onChange={(event) => setGarden(event.target.checked)} /> Beer garden</label><label><input type="checkbox" checked={dogFriendly} onChange={(event) => setDogFriendly(event.target.checked)} /> Dog friendly</label><label><input type="checkbox" checked={excludeOutOfTown} onChange={(event) => setExcludeOutOfTown(event.target.checked)} /> In town</label></div></div><div className={styles.options}>{available.map(([id, venue]) => <button type="button" key={id} onClick={() => add(id)}><span><strong>{venue.name || "Unknown venue"}</strong><small>{venue.venueType || "pub"}{venue.food ? " · Food" : ""}</small></span><span aria-hidden="true">+</span></button>)}{available.length === 0 && <p>No matching venues.</p>}</div></Modal.Body></Modal>
    <Modal show={Boolean(voterDetails)} onHide={() => setVoterDetails(null)} centered><Modal.Header closeButton><Modal.Title>Votes for {voterDetails?.name}</Modal.Title></Modal.Header><Modal.Body>{voterDetails?.voters.length > 0 && <ul className={styles.voterList}>{voterDetails.voters.map((person, index) => <li key={person.uid || index}>{person.name || "Member"}</li>)}</ul>}{voterDetails?.otherVotes > 0 && <p className="mb-0">{voterDetails.otherVotes} other {voterDetails.otherVotes === 1 ? "vote" : "votes"}</p>}</Modal.Body></Modal>
    {completion && <CompletePollModal venueName={completion.venueName} venueHasFood={completion.venueHasFood} availableRestaurants={completion.restaurantOptions.length ? completion.restaurantOptions : completion.allRestaurantVenues} restaurantSource={completion.restaurantOptions.length ? "poll" : "system"} chosenRestaurantId={restaurant} restaurantTime={restaurantTime} onRestaurantChange={(id) => { setRestaurant(id); setRestaurantTime(getDefaultRestaurantTime(id, restaurantTime)); }} onRestaurantTimeChange={setRestaurantTime} onConfirm={() => setCompletion(null)} onCancel={() => setCompletion(null)} />}
  </section>;
}
