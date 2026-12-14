// @ts-check

import { useState } from "react";
import { Modal, Overlay, Popover } from "react-bootstrap";
import { useSelector } from "react-redux";
import useVotes from "../../hooks/useVotes";
import useAttendance from "../../hooks/useAttendance";
import useRole from "../../hooks/useRole";
import useUserPrivateData from "../../hooks/useUserPrivateData";
import { usePollRows } from "../../hooks/usePollRows";
import { useVotableRow } from "../../hooks/useVotableRow";
import { useBallotActions } from "../../hooks/useBallotActions";
import { normalizeArrivalTime } from "../../utils/arrivalTime";
import { runAttendanceAction } from "../../utils/asyncErrorHandler";
import ShowAttendance from "./ShowAttendance";
import styles from "./PollVote.module.css";

/** @typedef {import("../../store").RootState} RootState */
/** @typedef {{ name?: string, venueType?: string, website?: string | null }} PollVenue */
/** @typedef {{ venues?: Record<string, PollVenue | boolean>, date?: string }} PollData */

/**
 * @param {{ poll_id: string, poll_data: PollData, venues?: Record<string, PollVenue | undefined>, on_complete: (venueId: string, venueName: string, pollId: string) => void, mode?: "vote" | "complete", mobile?: boolean }} props
 */
function PollVote({ poll_id, poll_data, venues = {}, on_complete, mode = "vote" }) {
  const userId = useSelector((state) => /** @type {RootState} */ (state).auth?.uid || "");
  const canVote = useRole("canVote") && Boolean(userId);
  const canShowVoters = useRole("canShowVoters");
  const canComplete = useRole("canCompletePoll");
  const voteState = useVotes(poll_id, userId, Boolean(userId));
  const attendanceState = useAttendance(poll_id, Boolean(userId));
  const privateData = useUserPrivateData(userId || null);
  const defaultEta = normalizeArrivalTime(privateData?.defaultArrivalTime);
  const rows = usePollRows(poll_data, venues);
  const { setAllAttendanceToCanCome, setAllAttendanceToCannotCome } = useBallotActions(poll_data, userId, attendanceState.setGlobalAttendanceStatus);
  const visibleIds = new Set(rows.map(([, id]) => id));
  const removedSelections = voteState.selectedOptionIds.filter((id) => id !== "any" && !visibleIds.has(id) && !(id in voteState.optionsById) && !(id in voteState.retrySelections));
  const removedRetries = Object.entries(voteState.retrySelections).filter(([id]) => !visibleIds.has(id));

  return <>
    {attendanceState.isLoading && <p role="status" className="small text-body-secondary">Loading attendance...</p>}
    {attendanceState.errorMessage && <p role="alert" className="small text-danger">Attendance unavailable: {attendanceState.errorMessage}</p>}
    <div className={styles.ballotWrap}>
      <table className={`${styles.ballotTable} ${mode === "vote" ? styles.votingTable : ""}`}>
        <thead><tr><th>Venue</th>{userId && <th>Votes</th>}{mode === "vote" && userId ? <th>Attendance</th> : mode === "complete" ? <th><span className="visually-hidden">Action</span></th> : null}</tr></thead>
        <tbody>{rows.filter(([, id]) => mode !== "complete" || id !== "any").map(([name, id]) => <PollRow
          key={id}
          venueId={id}
          venueName={id === "any" ? "Any venue" : name}
          venue={venues[id]}
          pollId={poll_id}
          mode={mode}
          userId={userId}
          canVote={canVote}
          canShowVoters={canShowVoters}
          canComplete={canComplete}
          voteState={voteState}
          attendanceState={attendanceState}
          defaultEta={defaultEta}
          setAllAttendanceToCanCome={setAllAttendanceToCanCome}
          setAllAttendanceToCannotCome={setAllAttendanceToCannotCome}
          onComplete={() => on_complete(id, name, poll_id)}
        />)}</tbody>
      </table>
    </div>
    {mode === "vote" && canVote && removedSelections.length > 0 && <div className="mt-2">{removedSelections.map((id) => <button key={id} type="button" className="btn btn-outline-secondary" disabled={voteState.pendingOptionIds.includes(id) || voteState.selectedOptionIds.includes("any")} title={voteState.selectedOptionIds.includes("any") ? "Remove your Any venue vote to edit individual votes" : undefined} onClick={() => voteState.changeVote(id, false)}>Withdraw vote for {venues[id]?.name || id} (removed)</button>)}</div>}
    {mode === "vote" && (voteState.errorMessage || removedRetries.length > 0) && <div className="alert alert-warning mt-2" role="status">
      {voteState.errorMessage && <p className="mb-2">{voteState.errorMessage}</p>}
      {removedRetries.map(([id, selected]) => <button key={id} type="button" className="btn btn-warning" disabled={voteState.pendingOptionIds.includes(id) || voteState.selectedOptionIds.includes("any")} title={voteState.selectedOptionIds.includes("any") ? "Remove your Any venue vote to edit individual votes" : undefined} onClick={() => voteState.retryVote(id)}>{selected ? "Retry vote for removed option" : "Retry withdrawal for a removed option"}</button>)}
    </div>}
  </>;
}

/**
 * @param {{ venueId: string, venueName: string, venue?: PollVenue, pollId: string, mode: "vote" | "complete", userId: string, canVote: boolean, canShowVoters: boolean, canComplete: boolean, voteState: ReturnType<typeof useVotes>, attendanceState: ReturnType<typeof useAttendance>, defaultEta: string, setAllAttendanceToCanCome: () => Promise<void>, setAllAttendanceToCannotCome: () => Promise<void>, onComplete: () => void }} props
 */
function PollRow({ venueId, venueName, venue, pollId, mode, userId, canVote, canShowVoters, canComplete, voteState, attendanceState, defaultEta, setAllAttendanceToCanCome, setAllAttendanceToCannotCome, onComplete }) {
  const [showVoters, setShowVoters] = useState(false);
  const [showAttendance, setShowAttendance] = useState(false);
  /** @type {[HTMLElement | null, import("react").Dispatch<import("react").SetStateAction<HTMLElement | null>>]} */
  const [etaTarget, setEtaTarget] = useState(null);
  const [etaDraft, setEtaDraft] = useState("");
  const row = useVotableRow(venueId, userId, voteState.optionsById, voteState.selectedOptionIds, voteState.pendingOptionIds, voteState.retrySelections, attendanceState.attendance, attendanceState.setAttendanceStatus, attendanceState.clearAttendance, voteState.changeVote, voteState.retryVote, attendanceState.setEta, attendanceState.clearEta, pollId, venue?.venueType || "pub");
  const isAny = venueId === "any";
  const anyVote = voteState.selectedOptionIds.includes("any");
  const selected = row.votedFor || (!isAny && anyVote);
  const option = voteState.optionsById[venueId];
  const voters = canShowVoters ? option?.voters || [] : [];
  const otherVotes = Math.max(0, row.voteCount - voters.length);
  const website = venue?.website?.trim();
  const websiteHref = website ? (/^https?:\/\//i.test(website) ? website : `https://${website}`) : "";
  const localAttendance = attendanceState.attendance[venueId];
  const inheritedAttendance = !isAny && !localAttendance?.canCome?.includes(userId) && !localAttendance?.cannotCome?.includes(userId);

  return <tr className={isAny ? styles.anyRow : ""}>
    <th scope="row"><div className={styles.ballotVenue}>
      {mode === "vote" && canVote && <button type="button" className={styles.voteTick} aria-label={`Vote for ${isAny ? "any venue" : venueName}`} aria-pressed={selected} aria-busy={row.votePending} disabled={row.votePending || (!isAny && anyVote)} title={!isAny && anyVote ? "Remove your Any venue vote to edit individual votes" : "Toggle vote"} onClick={row.voteHandler}>&#10003;</button>}
      <span>{mode === "complete" && canComplete ? <button type="button" className={styles.venueLink} onClick={onComplete}>{venueName}</button> : mode === "vote" && websiteHref ? <a href={websiteHref} target="_blank" rel="noopener noreferrer">{venueName}<span className="visually-hidden"> (opens in a new tab)</span></a> : venueName}<small>{isAny ? "Regardless of venue" : venue?.venueType || "pub"}</small></span>
    </div></th>
    {userId && <td className={styles.ballotVotes}>
      {canShowVoters && row.voteCount > 0 && <button type="button" className={styles.voterButton} aria-label={`Show voters for ${venueName}`} onClick={() => setShowVoters(true)}>{row.voteCount} {row.voteCount === 1 ? "vote" : "votes"}</button>}
      <span className={canShowVoters && row.voteCount > 0 ? styles.voteCount : ""}><strong>{row.voteCount}</strong> {row.voteCount === 1 ? "vote" : "votes"}</span>
      {voters.length > 0 && <span className={styles.voterNames}> · {voters.map((person) => person.name || "No Name Recorded").join(", ")}</span>}
      {mode === "vote" && canVote && row.retrySelection !== undefined && <button type="button" className="btn btn-sm btn-warning" disabled={row.votePending || (!isAny && anyVote)} title={!isAny && anyVote ? "Remove your Any venue vote to edit individual votes" : undefined} onClick={row.retryVoteHandler}>{row.retrySelection ? "Retry vote" : "Retry withdrawal"}</button>}
    </td>}
    {mode === "vote" && userId && <td className={styles.ballotAttendance}><div className={styles.attendanceControls} aria-label={`Attendance for ${isAny ? "the Meet" : venueName}`}>
      <div className={styles.responses}>
        <button type="button" aria-pressed={row.userCanCome} disabled={inheritedAttendance && row.userCanCome} title={inheritedAttendance && row.userCanCome ? "Change the Any-Venue response to withdraw this attendance" : "Mark that you can come"} onClick={() => runAttendanceAction(() => row.userCanCome ? row.clearAttendanceHandler() : isAny ? setAllAttendanceToCanCome() : row.setAttendanceStatusHandler("canCome"))}>Going</button>
        <button type="button" aria-pressed={row.userCannotCome} disabled={inheritedAttendance && row.userCannotCome} title={inheritedAttendance && row.userCannotCome ? "Change the Any-Venue response to withdraw this attendance" : "Mark that you cannot come"} onClick={() => runAttendanceAction(() => row.userCannotCome ? row.clearAttendanceHandler() : isAny ? setAllAttendanceToCannotCome() : row.setAttendanceStatusHandler("cannotCome"))}>Can't go</button>
      </div>
      <div className={styles.etaSlot}>{!isAny && row.userCanCome && <><button type="button" className={styles.etaButton} aria-label={`${row.userEta ? "Edit" : "Add"} ETA for ${venueName}`} title={`${row.userEta ? "Edit" : "Add"} ETA`} aria-expanded={Boolean(etaTarget)} onClick={(event) => { setEtaDraft(row.userEta || defaultEta); setEtaTarget(event.currentTarget); }}>&#x23f1;&#xfe0e;</button>{row.userEta && <span className={styles.etaTime}>{row.userEta}</span>}</>}</div>
      <div className={styles.attendanceDetailsSlot}>{(row.canCome.length > 0 || row.cannotCome.length > 0) && <button type="button" className={styles.attendanceDetails} aria-label={`View attendance for ${venueName}`} title="View attendance" onClick={() => setShowAttendance(true)}>&#9776;</button>}</div>
    </div></td>}
    {mode === "complete" && <td>{canComplete && <button type="button" className="btn btn-sm btn-outline-primary" onClick={onComplete}>Choose <span className="visually-hidden">{venueName}</span></button>}</td>}
    <Modal show={showVoters} onHide={() => setShowVoters(false)} centered aria-label={`Votes for ${venueName}`}><Modal.Header closeButton><Modal.Title>Votes for {venueName}</Modal.Title></Modal.Header><Modal.Body>{voters.length > 0 && <ul>{voters.map((person) => <li key={person.uid}>{person.name || "No Name Recorded"}</li>)}</ul>}{otherVotes > 0 && <p>{otherVotes} other {otherVotes === 1 ? "vote" : "votes"}</p>}</Modal.Body></Modal>
    {showAttendance && <ShowAttendance voters={canShowVoters ? option?.voterUids || [] : []} voterProfiles={voteState.voterProfiles} attendanceProfiles={attendanceState.attendanceProfiles} showVoters={canShowVoters} canCome={row.canCome} cannotCome={row.cannotCome} eta={attendanceState.attendance[venueId]?.eta} on_cancel={() => setShowAttendance(false)} />}
    <Overlay show={Boolean(etaTarget)} target={etaTarget} placement="bottom-end" popperConfig={{ strategy: "fixed", modifiers: [{ name: "preventOverflow", options: { boundary: "viewport", padding: 8 } }] }} rootClose onHide={() => setEtaTarget(null)} container={document.body} transition={false}>
      <Popover id={`poll-eta-${pollId}-${venueId}`} role="dialog" aria-label={`ETA for ${venueName}`}><Popover.Header as="h3">ETA for {venueName}</Popover.Header><Popover.Body><form onSubmit={async (event) => { event.preventDefault(); if (!etaDraft) return; await row.setEtaHandler(etaDraft); setEtaTarget(null); }}><label>Arrival time<input type="time" className="form-control form-control-sm" value={etaDraft} onChange={(event) => setEtaDraft(event.target.value)} autoFocus required /></label><div className={styles.etaActions}><button type="submit" className="btn btn-sm btn-success">Save</button>{row.userEta && <button type="button" className="btn btn-sm btn-outline-secondary" onClick={async () => { await row.clearEtaHandler(); setEtaTarget(null); }}>Clear</button>}<button type="button" className="btn btn-sm btn-link" onClick={() => setEtaTarget(null)}>Cancel</button></div></form></Popover.Body></Popover>
    </Overlay>
  </tr>;
}

export default PollVote;
