package meets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"last_orders/internal/lastorders/components/attendancecache"
	"last_orders/internal/lastorders/components/attendancestats"
	"last_orders/internal/lastorders/components/autopopulate"
	"last_orders/internal/lastorders/components/currentmeetcache"
	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/meetcache"
	"last_orders/internal/lastorders/components/sse"
	"last_orders/internal/lastorders/components/venuecache"
	"last_orders/internal/lastorders/components/votecache"
	"last_orders/internal/lastorders/components/winningstats"
	"last_orders/internal/lastorders/services/meetwrite"
)

type reader interface {
	Get(context.Context, string) (meetcache.Snapshot, error)
}

type GroupAuthorizer interface {
	CanRead(context.Context, string, string) (bool, error)
}

type GroupMemberAuthorizer interface {
	IsMember(context.Context, string, string) (bool, error)
}

type venueReader interface {
	GetForMeet(context.Context, string) (venuecache.VenueProjection, bool, error)
}

type currentReader interface {
	Get(context.Context, string) (currentmeetcache.Snapshot, error)
	Renew(context.Context, string, string) error
	CurrentDate() string
}

type openMeetsReader interface {
	GetOpen(context.Context, string) (currentmeetcache.Snapshot, error)
	RenewOpen(context.Context, string) error
}

type votingReader interface {
	Get(context.Context, string) (votecache.Snapshot, error)
}

type voterVisibilityReader interface {
	VisibleProfiles(context.Context, []string) map[string]votecache.VoterProfile
}

type attendanceReader interface {
	Get(context.Context, string) (attendancecache.Snapshot, error)
}

type attendanceProfileReader interface {
	PublicProfiles(context.Context, []string) (map[string]attendancecache.Profile, error)
}

type attendanceStatisticsResult = attendancestats.Result

type attendanceStatisticsReader interface {
	Read(context.Context, string, string) (attendanceStatisticsResult, error)
}

type winningStatisticsReader interface {
	Read(context.Context, string, int) (winningstats.Result, error)
}

type autopopulateReader interface {
	Preview(context.Context, string) (string, autopopulate.Pools, error)
}

type detailedCandidateWriter interface {
	ChangeCandidateDetailed(context.Context, string, string, string, bool) (meetwrite.Meet, bool, error)
}

type pastMeetsReader interface {
	Today() string
	List(context.Context, string, string, int, string, string) ([]meetcache.Projection, bool, error)
}

type MeetWriter interface {
	Create(context.Context, string, string, string) (meetwrite.Meet, error)
	GroupID(context.Context, string) (string, error)
	ChangeCandidate(context.Context, string, string, string, bool) (meetwrite.Meet, error)
	Complete(context.Context, string, string, string, string, string) (meetwrite.Meet, error)
	Reschedule(context.Context, string, meetwrite.RescheduleInput, string) (meetwrite.Meet, error)
	Delete(context.Context, string, string) error
	ChangeVote(context.Context, string, string, string, bool) (meetwrite.VoteResult, error)
}

type AttendanceWriter interface {
	GroupID(context.Context, string) (string, error)
	SetAttendance(context.Context, string, string, string, string) error
	PatchAttendance(context.Context, string, string, string, string, bool, *string) error
	ClearAttendance(context.Context, string, string, string) error
}

type Endpoint struct {
	Reader              reader
	Venues              venueReader
	Groups              GroupAuthorizer
	Members             GroupMemberAuthorizer
	Auth                firebaseauth.Verifier
	Current             currentReader
	Open                openMeetsReader
	CurrentReady        <-chan struct{}
	CurrentHub          *sse.Hub
	Cursors             *sse.CursorCodec
	Past                pastMeetsReader
	Voting              votingReader
	Profiles            voterVisibilityReader
	AttendanceSnapshots attendanceReader
	AttendanceProfiles  attendanceProfileReader
	AttendanceHub       *sse.Hub
	AttendanceReady     <-chan struct{}
	Statistics          attendanceStatisticsReader
	WinningStatistics   winningStatisticsReader
	Autopopulate        autopopulateReader
	VotingHub           *sse.Hub
	VotingReady         <-chan struct{}
	Writer              MeetWriter
	DetailedWriter      detailedCandidateWriter
	Attendance          AttendanceWriter
	WriteAccess         WriteAuthorizer
}

type venueSummary struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Name       string  `json:"name"`
	Address    string  `json:"address"`
	WebsiteURL *string `json:"website_url"`
	ImageURL   *string `json:"image_url"`
	VenueType  string  `json:"venue_type"`
}

type missingVenueReference struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type meetResponse struct {
	ID                string   `json:"id"`
	GroupID           string   `json:"group_id"`
	Date              string   `json:"date"`
	VotingComplete    bool     `json:"voting_complete"`
	Venue             any      `json:"venue"`
	CandidateVenueIDs []string `json:"candidate_venue_ids"`
	RestaurantID      *string  `json:"restaurant_id"`
	RestaurantTime    *string  `json:"restaurant_time"`
	PreviousVenueIDs  []string `json:"previous_venue_ids"`
}

type currentMeetsResponse struct {
	Cursor string         `json:"cursor"`
	Meets  []meetResponse `json:"meets"`
}

type voterSummary struct {
	ID       string  `json:"id"`
	Name     *string `json:"name,omitempty"`
	PhotoURL *string `json:"photo_url,omitempty"`
}

type votingOptionResponse struct {
	ID             string         `json:"id"`
	Total          int            `json:"total"`
	AnonymousCount int            `json:"anonymous_count"`
	Voters         []voterSummary `json:"voters"`
}

type votingSnapshotResponse struct {
	Options           []votingOptionResponse `json:"options"`
	SelectedOptionIDs []string               `json:"selected_option_ids"`
	VoteRevision      *string                `json:"vote_revision"`
	Cursor            string                 `json:"cursor"`
}

type meetVotingSnapshotResponse struct {
	MeetID            string                 `json:"meet_id"`
	Options           []votingOptionResponse `json:"options"`
	SelectedOptionIDs []string               `json:"selected_option_ids"`
	VoteRevision      *string                `json:"vote_revision"`
}

type groupVotingSnapshotResponse struct {
	Cursor string                       `json:"cursor"`
	Meets  []meetVotingSnapshotResponse `json:"meets"`
}

type attendanceEntryResponse struct {
	CanCome    []string          `json:"can_come"`
	CannotCome []string          `json:"cannot_come"`
	ETA        map[string]string `json:"eta"`
}

type attendanceParticipantResponse struct {
	ID       string  `json:"id"`
	Name     *string `json:"name,omitempty"`
	PhotoURL *string `json:"photo_url,omitempty"`
}

type attendanceSnapshotResponse struct {
	MeetID       string                                   `json:"meet_id"`
	Entries      map[string]attendanceEntryResponse       `json:"entries"`
	Participants map[string]attendanceParticipantResponse `json:"participants"`
	Revision     *string                                  `json:"revision"`
	Cursor       string                                   `json:"cursor"`
}

type groupAttendanceSnapshotResponse struct {
	Cursor string                       `json:"cursor"`
	Meets  []attendanceSnapshotResponse `json:"meets"`
}

// maxStreamedVotingMeets bounds the Meets one Group votes stream may follow.
const maxStreamedVotingMeets = 50

type pastMeetsResponse struct {
	Meets      []pastMeetResponse `json:"meets"`
	NextCursor *string            `json:"next_cursor"`
}

type pastMeetResponse struct {
	ID    string `json:"id"`
	Date  string `json:"date"`
	Venue any    `json:"venue"`
}

type pastMeetPosition struct {
	Date string `json:"date"`
	ID   string `json:"id"`
}

const pastMeetsCursorScope = "past-meets-v1"

func (e *Endpoint) Register(mux *http.ServeMux) {
	mux.Handle("POST /api/meets/{group_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.create)))
	mux.Handle("PUT /api/meet/{meet_id}/candidates/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.addCandidate)))
	mux.Handle("DELETE /api/meet/{meet_id}/candidates/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.removeCandidate)))
	mux.Handle("POST /api/meet/{meet_id}/complete", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.complete)))
	mux.Handle("POST /api/meet/{meet_id}/reschedule", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.reschedule)))
	mux.Handle("DELETE /api/meet/{meet_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.delete)))
	mux.Handle("PUT /api/meet/{meet_id}/votes/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.addVote)))
	mux.Handle("DELETE /api/meet/{meet_id}/votes/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.removeVote)))
	mux.Handle("PUT /api/meet/{meet_id}/attendance/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.setAttendance)))
	mux.Handle("PATCH /api/meet/{meet_id}/attendance/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.patchAttendance)))
	mux.Handle("DELETE /api/meet/{meet_id}/attendance/{venue_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.clearAttendance)))
	mux.Handle("GET /api/meet/{meet_id}/attendance", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.attendance)))
	mux.Handle("GET /api/meets/{group_id}/attendance/stream", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.groupAttendanceStream)))
	mux.Handle("GET /api/meet/{meet_id}", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.get)))
	mux.Handle("GET /api/meet/{meet_id}/votes", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.votes)))
	mux.Handle("GET /api/meets/{group_id}/votes/stream", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.groupVoteStream)))
	mux.Handle("GET /api/meets/{group_id}/current", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.current)))
	mux.Handle("GET /api/meets/{group_id}/current/stream", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.currentStream)))
	mux.Handle("GET /api/meets/{group_id}/open", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.open)))
	mux.Handle("GET /api/meets/{group_id}/open/stream", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.openStream)))
	mux.Handle("GET /api/meets/{group_id}/past", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.past)))
	mux.Handle("GET /api/attendance/statistics", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.attendanceStatistics)))
	mux.Handle("GET /api/groups/{group_id}/winning-statistics", firebaseauth.OptionalMiddleware(e.Auth, http.HandlerFunc(e.winningStatistics)))
	mux.Handle("GET /api/meet/{meet_id}/candidate-pool-preview", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.candidatePoolPreview)))
	mux.Handle("POST /api/meet/{meet_id}/autopopulate", firebaseauth.Middleware(e.Auth, http.HandlerFunc(e.autopopulate)))
}

type autopopulateResult struct {
	Additions  []autopopulate.Candidate `json:"additions"`
	Outcome    string                   `json:"outcome"`
	Exhausted  bool                     `json:"exhausted"`
	StopReason string                   `json:"stop_reason,omitempty"`
	Uncertain  bool                     `json:"uncertain,omitempty"`
}

func (e *Endpoint) candidatePoolPreview(w http.ResponseWriter, r *http.Request) {
	if e.Autopopulate == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "candidate_preview_unavailable", "Candidate preview is temporarily unavailable.")
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "admin")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Preview access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Administrator access is required.")
		return
	}
	_, pools, err := e.Autopopulate.Preview(r.Context(), r.PathValue("meet_id"))
	if err != nil {
		if errors.Is(err, autopopulate.ErrMeetNotFound) {
			firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
			return
		}
		if errors.Is(err, autopopulate.ErrMeetClosed) {
			firebaseauth.WriteError(w, http.StatusConflict, "meet_closed", "Candidate preview is only available while voting is open.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "candidate_preview_unavailable", "Candidate preview is temporarily unavailable.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(pools)
}

func (e *Endpoint) autopopulate(w http.ResponseWriter, r *http.Request) {
	if e.Autopopulate == nil || e.Groups == nil || e.Writer == nil || e.DetailedWriter == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "autopopulate_unavailable", "Autopopulate is temporarily unavailable.")
		return
	}
	meetID := r.PathValue("meet_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canAddPubToPoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to change Meet candidates.")
		return
	}
	_, pools, err := e.Autopopulate.Preview(r.Context(), meetID)
	if err != nil {
		if errors.Is(err, autopopulate.ErrMeetNotFound) {
			firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
			return
		}
		if errors.Is(err, autopopulate.ErrMeetClosed) {
			firebaseauth.WriteError(w, http.StatusConflict, "meet_closed", "Autopopulate is only available while voting is open.")
			return
		}
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "autopopulate_unavailable", "Autopopulate data is temporarily unavailable.")
		return
	}
	result := autopopulateResult{Additions: []autopopulate.Candidate{}}
	attempted := map[string]bool{}
	attempt := func(candidate autopopulate.Candidate) (bool, error) {
		if attempted[candidate.ID] {
			return false, nil
		}
		attempted[candidate.ID] = true
		_, added, writeErr := e.DetailedWriter.ChangeCandidateDetailed(r.Context(), meetID, candidate.ID, currentUID(r.Context()), true)
		if errors.Is(writeErr, meetwrite.ErrVenueNotFound) {
			return false, nil
		}
		if writeErr != nil {
			return false, writeErr
		}
		if added {
			result.Additions = append(result.Additions, candidate)
		}
		return added, nil
	}
	for groupIndex, candidates := range pools.SelectionGroups() {
		for _, candidate := range candidates {
			if len(result.Additions) == 3 {
				break
			}
			added, writeErr := attempt(candidate)
			if writeErr != nil {
				result.Outcome = "aborted"
				result.StopReason = "candidate_add_failed"
				if errors.Is(writeErr, meetwrite.ErrInvalidState) {
					result.StopReason = "meet_closed"
				}
				code := status.Code(writeErr)
				result.Uncertain = code == codes.Unavailable || code == codes.DeadlineExceeded || code == codes.Unknown || code == codes.Internal || code == codes.Canceled
				if result.Uncertain {
					result.Outcome = "uncertain"
				} else if len(result.Additions) > 0 {
					result.Outcome = "partial"
				} else {
					result.Outcome = "aborted"
				}
				result.Exhausted = false
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				_ = json.NewEncoder(w).Encode(result)
				return
			}
			if added && groupIndex < 3 {
				break
			}
		}
	}
	result.Exhausted = len(result.Additions) < 3
	if result.Exhausted {
		result.Outcome = "exhausted"
	} else {
		result.Outcome = "complete"
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(result)
}

func (e *Endpoint) winningStatistics(w http.ResponseWriter, r *http.Request) {
	if e.WinningStatistics == nil || e.Groups == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "winning_statistics_unavailable", "Winning statistics are temporarily unavailable.")
		return
	}
	groupID := r.PathValue("group_id")
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	years := 1
	if values, ok := r.URL.Query()["years"]; ok {
		if len(values) != 1 {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The statistics window is invalid.")
			return
		}
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > 100 {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The statistics window is invalid.")
			return
		}
		years = parsed
	}
	result, err := e.WinningStatistics.Read(r.Context(), groupID, years)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "winning_statistics_unavailable", "Winning statistics are temporarily unavailable.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(result)
}

type attendanceUpdateRequest struct {
	Status string `json:"status"`
}

func (e *Endpoint) attendanceStatistics(w http.ResponseWriter, r *http.Request) {
	if e.Statistics == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_statistics_unavailable", "Attendance statistics are temporarily unavailable.")
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "admin")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_statistics_unavailable", "Attendance statistics are temporarily unavailable.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "Administrator access is required.")
		return
	}
	start := r.URL.Query().Get("start")
	end := r.URL.Query().Get("end")
	result, err := e.Statistics.Read(r.Context(), start, end)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_statistics_unavailable", "Attendance statistics are temporarily unavailable.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}

func (e *Endpoint) patchAttendance(w http.ResponseWriter, r *http.Request) {
	if e.Attendance == nil || e.Members == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_unavailable", "Attendance updates are temporarily unavailable.")
		return
	}
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&fields); err != nil || fields == nil || len(fields) == 0 || len(fields) > 2 {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	statusPresent, statusPointer, validStatus := decodeOptionalString(fields, "status")
	etaPresent, etaPointer, validETA := decodeOptionalString(fields, "eta")
	if len(fields) == 2 && (!statusPresent || !etaPresent) {
		validStatus = false
	}
	if len(fields) == 1 && !statusPresent && !etaPresent {
		validStatus = false
	}
	if !validStatus || (statusPresent && statusPointer != nil && *statusPointer != "attending" && *statusPointer != "not_attending") || !validETA {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	status := ""
	if statusPresent {
		if statusPointer == nil {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
			return
		}
		status = *statusPointer
	}
	if !e.authorizeAttendanceMember(w, r) {
		return
	}
	if err := e.Attendance.PatchAttendance(r.Context(), r.PathValue("meet_id"), r.PathValue("venue_id"), currentUID(r.Context()), status, etaPresent, etaPointer); e.writeServiceError(w, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) setAttendance(w http.ResponseWriter, r *http.Request) {
	if e.Attendance == nil || e.Members == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_unavailable", "Attendance updates are temporarily unavailable.")
		return
	}
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&fields); err != nil || fields == nil || len(fields) != 1 {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	statusRaw, ok := fields["status"]
	if !ok {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	var update attendanceUpdateRequest
	if err := json.Unmarshal(statusRaw, &update.Status); err != nil || (update.Status != "attending" && update.Status != "not_attending") {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The attendance request is invalid.")
		return
	}
	if !e.authorizeAttendanceMember(w, r) {
		return
	}
	if err := e.Attendance.SetAttendance(r.Context(), r.PathValue("meet_id"), r.PathValue("venue_id"), currentUID(r.Context()), update.Status); e.writeServiceError(w, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) clearAttendance(w http.ResponseWriter, r *http.Request) {
	if e.Attendance == nil || e.Members == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_unavailable", "Attendance updates are temporarily unavailable.")
		return
	}
	if !e.authorizeAttendanceMember(w, r) {
		return
	}
	if err := e.Attendance.ClearAttendance(r.Context(), r.PathValue("meet_id"), r.PathValue("venue_id"), currentUID(r.Context())); e.writeServiceError(w, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) attendance(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.AttendanceSnapshots == nil || e.AttendanceProfiles == nil || e.Reader == nil || e.Groups == nil || e.Cursors == nil {
		writeAttendanceUnavailable(w)
		return
	}
	meetID := r.PathValue("meet_id")
	meet, err := e.Reader.Get(r.Context(), meetID)
	if errors.Is(err, meetcache.ErrNotFound) {
		writeAttendanceNotFound(w)
		return
	}
	if err != nil {
		writeAttendanceUnavailable(w)
		return
	}
	allowed, err := e.Groups.CanRead(r.Context(), principal.UID, meet.Projection.GroupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		writeAttendanceNotFound(w)
		return
	}
	snapshot, err := e.AttendanceSnapshots.Get(r.Context(), meetID)
	if err != nil {
		writeAttendanceReadError(w, err)
		return
	}
	response, err := e.attendanceResponse(r.Context(), meetID, meet.Projection, snapshot)
	if err != nil {
		writeAttendanceUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) groupAttendanceStream(w http.ResponseWriter, r *http.Request) {
	if e.AttendanceSnapshots == nil || e.AttendanceProfiles == nil || e.Reader == nil || e.Groups == nil || e.Cursors == nil || e.AttendanceHub == nil || e.AttendanceReady == nil {
		w.Header().Set("Retry-After", "1")
		writeAttendanceUnavailable(w)
		return
	}
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	groupID := r.PathValue("group_id")
	meetIDs, ok := streamedVotingMeetIDs(r.URL.Query()["meet_id"])
	if !ok {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request",
			fmt.Sprintf("Supply between 1 and %d distinct, non-empty meet_id values.", maxStreamedVotingMeets))
		return
	}
	viewKeys := make([]string, len(meetIDs))
	for index, meetID := range meetIDs {
		viewKeys[index] = "attendance:" + meetID
	}
	stream := &sse.Handler{
		Hub: e.AttendanceHub, Ready: e.AttendanceReady,
		ViewKeys: viewKeys, AuthorizationScope: "attendance-group:" + groupID,
		UID: principal.UID, EventName: "attendance_snapshots",
		SnapshotFailureStatus: http.StatusServiceUnavailable,
		Authorize: func(ctx context.Context) (bool, int) {
			allowed, err := e.Groups.CanRead(ctx, currentUID(ctx), groupID)
			if err != nil {
				return false, http.StatusServiceUnavailable
			}
			if !allowed {
				return false, http.StatusNotFound
			}
			for _, meetID := range meetIDs {
				meet, err := e.Reader.Get(ctx, meetID)
				if errors.Is(err, meetcache.ErrNotFound) {
					return false, http.StatusNotFound
				}
				if err != nil {
					return false, http.StatusServiceUnavailable
				}
				if meet.Projection.GroupID != groupID {
					return false, http.StatusNotFound
				}
			}
			return true, http.StatusNotFound
		},
		Snapshot: func(ctx context.Context, cursor sse.CursorInput) (sse.ViewSnapshot, error) {
			response := groupAttendanceSnapshotResponse{Meets: make([]attendanceSnapshotResponse, 0, len(meetIDs))}
			var sequence int64 = -1
			for _, meetID := range meetIDs {
				meet, err := e.Reader.Get(ctx, meetID)
				if err != nil {
					return sse.ViewSnapshot{}, err
				}
				if meet.Projection.GroupID != groupID {
					return sse.ViewSnapshot{}, meetcache.ErrNotFound
				}
				attendance, err := e.AttendanceSnapshots.Get(ctx, meetID)
				if err != nil {
					return sse.ViewSnapshot{}, err
				}
				meetResponse, err := e.attendanceResponse(ctx, meetID, meet.Projection, attendance)
				if err != nil {
					return sse.ViewSnapshot{}, err
				}
				response.Meets = append(response.Meets, meetResponse)
				if sequence < 0 || attendance.Sequence < sequence {
					sequence = attendance.Sequence
				}
			}
			if cursor.Supplied {
				_, _ = e.Cursors.Validate(cursor.Value, sse.CursorExpectation{
					Stream: "group-attendance-v1", Resource: groupID, Generation: "group-attendance-v1", HighWater: sequence,
				})
			}
			token, err := e.Cursors.Encode(sse.CursorClaims{
				Stream: "group-attendance-v1", Resource: groupID, Generation: "group-attendance-v1", Sequence: sequence,
			})
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			response.Cursor = token
			encoded, err := json.Marshal(response)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			return sse.ViewSnapshot{Data: encoded, Cursor: token, Sequence: sequence}, nil
		},
	}
	stream.ServeHTTP(w, r)
}

func (e *Endpoint) attendanceResponse(ctx context.Context, meetID string, meet meetcache.Projection, snapshot attendancecache.Snapshot) (attendanceSnapshotResponse, error) {
	userIDs := make(map[string]struct{})
	for _, entry := range snapshot.Entries {
		for _, uid := range entry.CanCome {
			userIDs[uid] = struct{}{}
		}
		for _, uid := range entry.CannotCome {
			userIDs[uid] = struct{}{}
		}
	}
	profileIDs := make([]string, 0, len(userIDs))
	for uid := range userIDs {
		profileIDs = append(profileIDs, uid)
	}
	sort.Strings(profileIDs)
	profiles, err := e.AttendanceProfiles.PublicProfiles(ctx, profileIDs)
	if err != nil {
		return attendanceSnapshotResponse{}, err
	}
	entries := make(map[string]attendanceEntryResponse, len(snapshot.Entries))
	anyEntry := snapshot.Entries["any"]
	for venueID, entry := range snapshot.Entries {
		canCome := make(map[string]struct{}, len(entry.CanCome))
		for _, uid := range entry.CanCome {
			canCome[uid] = struct{}{}
		}
		for _, uid := range entry.CannotCome {
			delete(canCome, uid)
		}
		if venueID != "any" && venueID != meet.RestaurantID && (venueID == meet.SelectedVenueID || contains(meet.CandidateVenueIDs, venueID)) {
			for _, uid := range anyEntry.CanCome {
				if !contains(entry.CannotCome, uid) {
					canCome[uid] = struct{}{}
				}
			}
		}
		etas := make(map[string]string, len(entry.ETA))
		for uid, eta := range entry.ETA {
			if _, ok := canCome[uid]; ok {
				etas[uid] = eta
			}
		}
		entries[venueID] = attendanceEntryResponse{
			CanCome: append([]string{}, entry.CanCome...), CannotCome: append([]string{}, entry.CannotCome...), ETA: etas,
		}
	}
	participants := make(map[string]attendanceParticipantResponse, len(profiles))
	for uid, profile := range profiles {
		participants[uid] = attendanceParticipantResponse{ID: profile.ID, Name: profile.Name, PhotoURL: profile.PhotoURL}
	}
	var revision *string
	if snapshot.Revision != nil {
		value := snapshot.Revision.UTC().Format(time.RFC3339Nano)
		revision = &value
	}
	token, err := e.Cursors.Encode(sse.CursorClaims{
		Stream: "attendance-v1", Resource: meetID, Generation: "attendance-v1", Sequence: snapshot.Sequence,
	})
	if err != nil {
		return attendanceSnapshotResponse{}, err
	}
	return attendanceSnapshotResponse{MeetID: meetID, Entries: entries, Participants: participants, Revision: revision, Cursor: token}, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (e *Endpoint) authorizeAttendanceMember(w http.ResponseWriter, r *http.Request) bool {
	meetID := r.PathValue("meet_id")
	groupID, err := e.Attendance.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return false
	}
	allowed, err := e.Members.IsMember(r.Context(), currentUID(r.Context()), groupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Group membership could not be verified.")
		return false
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "group_membership_required", "Only Group members can change attendance.")
		return false
	}
	return true
}

func (e *Endpoint) delete(w http.ResponseWriter, r *http.Request) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	meetID := r.PathValue("meet_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canCreatePoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to delete Meets.")
		return
	}
	if err := e.Writer.Delete(r.Context(), meetID, currentUID(r.Context())); err != nil {
		e.writeServiceError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) reschedule(w http.ResponseWriter, r *http.Request) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
		return
	}
	if _, hasDate := fields["date"]; hasDate {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "A Meet date cannot be changed by rescheduling.")
		return
	}
	for key := range fields {
		if key != "venue_id" && key != "restaurant_id" && key != "restaurant_time" {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
			return
		}
	}
	input := meetwrite.RescheduleInput{}
	var valid bool
	if input.VenueIDSet, input.VenueID, valid = decodeOptionalString(fields, "venue_id"); !valid {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
		return
	}
	if input.RestaurantIDSet, input.RestaurantID, valid = decodeOptionalString(fields, "restaurant_id"); !valid {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
		return
	}
	if input.RestaurantTimeSet, input.RestaurantTime, valid = decodeOptionalString(fields, "restaurant_time"); !valid {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The reschedule request is invalid.")
		return
	}
	meetID := r.PathValue("meet_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canCompletePoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to reschedule Meets.")
		return
	}
	updated, err := e.Writer.Reschedule(r.Context(), meetID, input, currentUID(r.Context()))
	if e.writeServiceError(w, err) {
		return
	}
	e.writeMeet(w, http.StatusOK, updated)
}

func decodeOptionalString(fields map[string]json.RawMessage, key string) (bool, *string, bool) {
	value, exists := fields[key]
	if !exists {
		return false, nil, true
	}
	if string(value) == "null" {
		return true, nil, true
	}
	var decoded string
	if err := json.Unmarshal(value, &decoded); err != nil {
		return true, nil, false
	}
	return true, &decoded, true
}

func (e *Endpoint) complete(w http.ResponseWriter, r *http.Request) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	var request struct {
		VenueID        string `json:"venue_id"`
		RestaurantID   string `json:"restaurant_id"`
		RestaurantTime string `json:"restaurant_time"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The completion request is invalid.")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The completion request is invalid.")
		return
	}
	meetID := r.PathValue("meet_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canCompletePoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to complete Meets.")
		return
	}
	completed, err := e.Writer.Complete(r.Context(), meetID, request.VenueID, request.RestaurantID, request.RestaurantTime, currentUID(r.Context()))
	if e.writeServiceError(w, err) {
		return
	}
	e.writeMeet(w, http.StatusOK, completed)
}

func (e *Endpoint) addCandidate(w http.ResponseWriter, r *http.Request) {
	e.changeCandidate(w, r, true)
}

func (e *Endpoint) removeCandidate(w http.ResponseWriter, r *http.Request) {
	e.changeCandidate(w, r, false)
}

func (e *Endpoint) addVote(w http.ResponseWriter, r *http.Request) {
	e.changeVote(w, r, true)
}

func (e *Endpoint) removeVote(w http.ResponseWriter, r *http.Request) {
	e.changeVote(w, r, false)
}

func (e *Endpoint) changeVote(w http.ResponseWriter, r *http.Request, add bool) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	meetID, venueID := r.PathValue("meet_id"), r.PathValue("venue_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	uid := currentUID(r.Context())
	allowed, err := e.WriteAccess.CanWrite(r.Context(), uid, "canVote")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Vote access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to vote.")
		return
	}
	result, err := e.Writer.ChangeVote(r.Context(), meetID, venueID, uid, add)
	if e.writeServiceError(w, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if result.UpdateTime != nil {
		w.Header().Set("X-Vote-Revision", result.UpdateTime.UTC().Format(time.RFC3339Nano))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Endpoint) changeCandidate(w http.ResponseWriter, r *http.Request, add bool) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	meetID, venueID := r.PathValue("meet_id"), r.PathValue("venue_id")
	groupID, err := e.Writer.GroupID(r.Context(), meetID)
	if e.writeServiceError(w, err) {
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canAddPubToPoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to change Meet candidates.")
		return
	}
	updated, err := e.Writer.ChangeCandidate(r.Context(), meetID, venueID, currentUID(r.Context()), add)
	if e.writeServiceError(w, err) {
		return
	}
	e.writeMeet(w, http.StatusOK, updated)
}

func (e *Endpoint) writeServiceError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, meetwrite.ErrInvalidInput):
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The Meet request is invalid.")
	case errors.Is(err, deletionguard.ErrDeletionInProgress):
		firebaseauth.WriteError(w, http.StatusConflict, "account_deletion_in_progress", "Participation cannot be added while account deletion is in progress.")
	case errors.Is(err, meetwrite.ErrGroupNotFound), errors.Is(err, meetwrite.ErrMeetNotFound), errors.Is(err, meetwrite.ErrVenueNotFound):
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested resource was not found.")
	case errors.Is(err, meetwrite.ErrInvalidState):
		firebaseauth.WriteError(w, http.StatusConflict, "invalid_state", "The Meet is not in a state that allows this operation.")
	default:
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to update the Meet.")
	}
	return true
}

func (e *Endpoint) writeMeet(w http.ResponseWriter, statusCode int, meet meetwrite.Meet) {
	if meet.VotingComplete && meet.SelectedVenueID == "" {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "write_response_unavailable", "The Meet was saved, but its Venue response could not be completed.")
		return
	}
	response := meetResponse{
		ID: meet.ID, GroupID: meet.GroupID, Date: meet.Date,
		VotingComplete: meet.VotingComplete, CandidateVenueIDs: meet.CandidateVenueIDs,
		Venue: nil, RestaurantID: optionalValue(meet.RestaurantID),
		RestaurantTime: optionalValue(meet.RestaurantTime), PreviousVenueIDs: meet.PreviousVenueIDs,
	}
	if meet.SelectedVenueID != "" {
		switch {
		case meet.SelectedVenueMissing && meet.SelectedVenue == nil:
			response.Venue = missingVenueReference{ID: meet.SelectedVenueID, Status: "missing"}
		case meet.SelectedVenue != nil && meet.SelectedVenue.ID == meet.SelectedVenueID &&
			meet.SelectedVenue.Name != "" && (meet.SelectedVenue.Status == "active" || meet.SelectedVenue.Status == "deleted"):
			venue := meet.SelectedVenue
			venueType := venue.VenueType
			if venueType == "" {
				venueType = "pub"
			}
			response.Venue = venueSummary{
				ID: venue.ID, Status: venue.Status, Name: venue.Name, Address: venue.Address,
				WebsiteURL: optionalValue(venue.WebsiteURL), ImageURL: optionalValue(venue.ImageURL), VenueType: venueType,
			}
		default:
			firebaseauth.WriteError(w, http.StatusServiceUnavailable, "write_response_unavailable", "The Meet was saved, but its Venue response could not be completed.")
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) create(w http.ResponseWriter, r *http.Request) {
	if e.Writer == nil || e.Groups == nil || e.WriteAccess == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "meet_write_unavailable", "Meet writes are temporarily unavailable.")
		return
	}
	var request struct {
		Date string `json:"date"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The Meet request is invalid.")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The Meet request is invalid.")
		return
	}
	groupID := r.PathValue("group_id")
	if groupID == "" {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "A Group ID is required.")
		return
	}
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	allowed, err := e.WriteAccess.CanWrite(r.Context(), currentUID(r.Context()), "canCreatePoll")
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusForbidden, "forbidden", "You are not allowed to create Meets.")
		return
	}
	created, err := e.Writer.Create(r.Context(), groupID, request.Date, currentUID(r.Context()))
	switch {
	case errors.Is(err, meetwrite.ErrInvalidInput):
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", "The Meet date is invalid.")
		return
	case errors.Is(err, meetwrite.ErrGroupNotFound):
		firebaseauth.WriteError(w, http.StatusNotFound, "group_not_found", "The requested Group was not found.")
		return
	case err != nil:
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to create the Meet.")
		return
	}
	response := meetResponse{
		ID: created.ID, GroupID: created.GroupID, Date: created.Date,
		CandidateVenueIDs: []string{}, PreviousVenueIDs: []string{},
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) past(w http.ResponseWriter, r *http.Request) {
	if e.Past == nil || e.Groups == nil || e.Cursors == nil {
		writePastUnavailable(w)
		return
	}
	groupID := r.PathValue("group_id")
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	today := e.Past.Today()
	limit, err := parsePastMeetsLimit(r)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var afterDate, afterID string
	if values, supplied := r.URL.Query()["before"]; supplied {
		if len(values) != 1 || values[0] == "" {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_cursor", "The past-Meets cursor is invalid.")
			return
		}
		claims, err := e.Cursors.Validate(values[0], sse.CursorExpectation{
			Stream: pastMeetsCursorScope, Resource: groupID, Generation: pastMeetsCursorScope,
			HighWater: 0, Date: today,
		})
		if err != nil {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_cursor", "The past-Meets cursor is invalid.")
			return
		}
		position, err := decodePastMeetPosition(claims.Position)
		if err != nil {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_cursor", "The past-Meets cursor is invalid.")
			return
		}
		if position.Date >= today {
			firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_cursor", "The past-Meets cursor is invalid.")
			return
		}
		afterDate, afterID = position.Date, position.ID
	}
	meets, hasNext, err := e.Past.List(r.Context(), groupID, today, limit, afterDate, afterID)
	if err != nil {
		writePastUnavailable(w)
		return
	}
	if len(meets) > limit {
		writePastUnavailable(w)
		return
	}
	response := pastMeetsResponse{Meets: make([]pastMeetResponse, 0, len(meets))}
	for _, meet := range meets {
		selectedVenue, err := e.selectedVenueResponse(r.Context(), meet.SelectedVenueID)
		if err != nil {
			writePastVenueUnavailable(w)
			return
		}
		response.Meets = append(response.Meets, pastMeetResponse{ID: meet.ID, Date: meet.Date, Venue: selectedVenue})
	}
	if hasNext && len(meets) > 0 {
		position, err := json.Marshal(pastMeetPosition{Date: meets[len(meets)-1].Date, ID: meets[len(meets)-1].ID})
		if err != nil {
			firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to create the past-Meets cursor.")
			return
		}
		claims := sse.CursorClaims{
			Stream: pastMeetsCursorScope, Resource: groupID, Generation: pastMeetsCursorScope,
			Date: today, Position: base64.RawURLEncoding.EncodeToString(position),
		}
		token, err := e.Cursors.Encode(claims)
		if err != nil {
			firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to create the past-Meets cursor.")
			return
		}
		response.NextCursor = &token
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func parsePastMeetsLimit(r *http.Request) (int, error) {
	values, supplied := r.URL.Query()["limit"]
	if !supplied {
		return 20, nil
	}
	if len(values) != 1 {
		return 0, fmt.Errorf("limit must be supplied once")
	}
	limit, err := strconv.Atoi(values[0])
	if err != nil || limit < 1 || limit > 100 {
		return 0, fmt.Errorf("limit must be between 1 and 100")
	}
	return limit, nil
}

func decodePastMeetPosition(encoded string) (pastMeetPosition, error) {
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > 512 {
		return pastMeetPosition{}, sse.ErrInvalidCursor
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var position pastMeetPosition
	if err := decoder.Decode(&position); err != nil || position.ID == "" {
		return pastMeetPosition{}, sse.ErrInvalidCursor
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return pastMeetPosition{}, sse.ErrInvalidCursor
	}
	date, err := time.Parse(time.DateOnly, position.Date)
	if err != nil || date.Format(time.DateOnly) != position.Date {
		return pastMeetPosition{}, sse.ErrInvalidCursor
	}
	return position, nil
}

func (e *Endpoint) selectedVenueResponse(ctx context.Context, venueID string) (any, error) {
	if venueID == "" {
		return nil, nil
	}
	if e.Venues == nil {
		return nil, errors.New("venue reader is unavailable")
	}
	venue, missing, err := e.Venues.GetForMeet(ctx, venueID)
	if err != nil {
		return nil, err
	}
	if missing {
		return missingVenueReference{ID: venueID, Status: "missing"}, nil
	}
	venueType := venue.VenueType
	if venueType == "" {
		venueType = "pub"
	}
	status := "active"
	if venue.DeletedOn != "" {
		status = "deleted"
	}
	return venueSummary{
		ID: venue.ID, Status: status, Name: venue.Name, Address: venue.Address,
		WebsiteURL: optionalValue(venue.Website), ImageURL: optionalValue(venue.PhotoURL), VenueType: venueType,
	}, nil
}

func (e *Endpoint) current(w http.ResponseWriter, r *http.Request) {
	if e.Current == nil || e.Groups == nil || e.Cursors == nil {
		writeCurrentUnavailable(w)
		return
	}
	groupID := r.PathValue("group_id")
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	snapshot, err := e.Current.Get(r.Context(), groupID)
	if err != nil {
		writeCurrentReadError(w, err)
		return
	}
	response, err := e.currentResponse(groupID, snapshot)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to encode the current-Meets snapshot.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) open(w http.ResponseWriter, r *http.Request) {
	if e.Open == nil || e.Groups == nil || e.Cursors == nil {
		writeOpenUnavailable(w)
		return
	}
	groupID := r.PathValue("group_id")
	if !e.authorizeGroupRead(w, r, groupID) {
		return
	}
	snapshot, err := e.Open.GetOpen(r.Context(), groupID)
	if err != nil {
		writeOpenUnavailable(w)
		return
	}
	response, err := e.openResponse(groupID, snapshot)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to encode the open-Meets snapshot.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) openStream(w http.ResponseWriter, r *http.Request) {
	if e.Open == nil || e.Groups == nil || e.Cursors == nil || e.CurrentHub == nil || e.CurrentReady == nil {
		w.Header().Set("Retry-After", "1")
		writeOpenUnavailable(w)
		return
	}
	groupID := r.PathValue("group_id")
	stream := &sse.Handler{
		Hub: e.CurrentHub, Ready: e.CurrentReady,
		ViewKey:            "open-meets:" + groupID,
		AuthorizationScope: "open-meets-group:" + groupID,
		UID:                currentUID(r.Context()), EventName: "open_meets",
		SnapshotFailureStatus: http.StatusServiceUnavailable,
		Authorize: func(ctx context.Context) (bool, int) {
			allowed, err := e.Groups.CanRead(ctx, currentUID(ctx), groupID)
			if err != nil {
				return false, http.StatusServiceUnavailable
			}
			if !allowed {
				return false, http.StatusNotFound
			}
			return true, http.StatusNotFound
		},
		Snapshot: func(ctx context.Context, cursor sse.CursorInput) (sse.ViewSnapshot, error) {
			snapshot, err := e.Open.GetOpen(ctx, groupID)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			if cursor.Supplied {
				_, _ = e.Cursors.Validate(cursor.Value, sse.CursorExpectation{
					Stream: "open-meets-v1", Resource: groupID, Generation: snapshot.Generation,
					HighWater: snapshot.Sequence,
				})
			}
			response, err := e.openResponse(groupID, snapshot)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			return sse.ViewSnapshot{Data: encoded, Cursor: response.Cursor, Sequence: snapshot.Sequence}, nil
		},
		Accepted: func(ctx context.Context) error {
			return e.Open.RenewOpen(ctx, groupID)
		},
	}
	stream.ServeHTTP(w, r)
}

func (e *Endpoint) currentStream(w http.ResponseWriter, r *http.Request) {
	if e.Current == nil || e.Groups == nil || e.Cursors == nil || e.CurrentHub == nil || e.CurrentReady == nil {
		w.Header().Set("Retry-After", "1")
		writeCurrentUnavailable(w)
		return
	}
	groupID := r.PathValue("group_id")
	date := e.Current.CurrentDate()
	var acceptedDate string
	stream := &sse.Handler{
		Hub: e.CurrentHub, Ready: e.CurrentReady,
		ViewKey:            fmt.Sprintf("current-meets:%s:%s", groupID, date),
		AuthorizationScope: "current-meets-group:" + groupID,
		UID:                currentUID(r.Context()), EventName: "current_meets",
		SnapshotFailureStatus: http.StatusServiceUnavailable,
		Authorize: func(ctx context.Context) (bool, int) {
			if e.Current.CurrentDate() != date {
				return false, http.StatusNotFound
			}
			allowed, err := e.Groups.CanRead(ctx, currentUID(ctx), groupID)
			if err != nil {
				return false, http.StatusServiceUnavailable
			}
			if !allowed {
				return false, http.StatusNotFound
			}
			return true, http.StatusNotFound
		},
		Snapshot: func(ctx context.Context, cursor sse.CursorInput) (sse.ViewSnapshot, error) {
			snapshot, err := e.Current.Get(ctx, groupID)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			if snapshot.Date != date {
				return sse.ViewSnapshot{}, currentmeetcache.ErrRetired
			}
			acceptedDate = snapshot.Date
			if cursor.Supplied {
				_, _ = e.Cursors.Validate(cursor.Value, sse.CursorExpectation{
					Stream: "current-meets-v1", Resource: groupID, Generation: snapshot.Generation,
					HighWater: snapshot.Sequence, Date: snapshot.Date,
				})
			}
			response, err := e.currentResponse(groupID, snapshot)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			return sse.ViewSnapshot{Data: encoded, Cursor: response.Cursor, Sequence: snapshot.Sequence}, nil
		},
		Accepted: func(ctx context.Context) error {
			if acceptedDate == "" {
				return currentmeetcache.ErrUnavailable
			}
			return e.Current.Renew(ctx, groupID, acceptedDate)
		},
	}
	stream.ServeHTTP(w, r)
}

func (e *Endpoint) authorizeGroupRead(w http.ResponseWriter, r *http.Request, groupID string) bool {
	allowed, err := e.Groups.CanRead(r.Context(), currentUID(r.Context()), groupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return false
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Group was not found.")
		return false
	}
	return true
}

func (e *Endpoint) currentResponse(groupID string, snapshot currentmeetcache.Snapshot) (currentMeetsResponse, error) {
	cursor, err := e.Cursors.Encode(sse.CursorClaims{
		Stream: "current-meets-v1", Resource: groupID, Generation: snapshot.Generation,
		Sequence: snapshot.Sequence, Date: snapshot.Date,
	})
	if err != nil {
		return currentMeetsResponse{}, err
	}
	return e.meetsResponse(snapshot, cursor)
}

func (e *Endpoint) openResponse(groupID string, snapshot currentmeetcache.Snapshot) (currentMeetsResponse, error) {
	cursor, err := e.Cursors.Encode(sse.CursorClaims{
		Stream: "open-meets-v1", Resource: groupID, Generation: snapshot.Generation,
		Sequence: snapshot.Sequence,
	})
	if err != nil {
		return currentMeetsResponse{}, err
	}
	return e.meetsResponse(snapshot, cursor)
}

func (e *Endpoint) meetsResponse(snapshot currentmeetcache.Snapshot, cursor string) (currentMeetsResponse, error) {
	response := currentMeetsResponse{Cursor: cursor, Meets: make([]meetResponse, 0, len(snapshot.Meets))}
	for _, item := range snapshot.Meets {
		var selectedVenue any
		if item.Venue != nil {
			selectedVenue = venueSummary{
				ID: item.Venue.ID, Status: item.Venue.Status, Name: item.Venue.Name,
				Address: item.Venue.Address, WebsiteURL: item.Venue.WebsiteURL,
				ImageURL: item.Venue.ImageURL, VenueType: item.Venue.VenueType,
			}
		} else if item.MissingVenueID != "" {
			selectedVenue = missingVenueReference{ID: item.MissingVenueID, Status: "missing"}
		}
		meet := item.Meet
		response.Meets = append(response.Meets, meetResponse{
			ID: meet.ID, GroupID: meet.GroupID, Date: meet.Date, VotingComplete: meet.VotingComplete,
			Venue: selectedVenue, CandidateVenueIDs: meet.CandidateVenueIDs,
			RestaurantID: optionalValue(meet.RestaurantID), RestaurantTime: optionalValue(meet.RestaurantTime),
			PreviousVenueIDs: meet.PreviousVenueIDs,
		})
	}
	return response, nil
}

func currentUID(ctx context.Context) string {
	principal, ok := firebaseauth.FromContext(ctx)
	if !ok {
		return ""
	}
	return principal.UID
}

func writeCurrentUnavailable(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Current Meets are temporarily unavailable.")
}

func writeAttendanceUnavailable(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusServiceUnavailable, "attendance_unavailable", "Attendance is temporarily unavailable.")
}

func writeAttendanceNotFound(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
}

func writeAttendanceReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, attendancecache.ErrNotFound) {
		writeAttendanceNotFound(w)
		return
	}
	if errors.Is(err, attendancecache.ErrUnavailable) || errors.Is(err, attendancecache.ErrRetired) {
		writeAttendanceUnavailable(w)
		return
	}
	firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to read attendance.")
}

func writeOpenUnavailable(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Open Meets are temporarily unavailable.")
}

func writePastUnavailable(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusServiceUnavailable, "past_meets_unavailable", "Past Meets are temporarily unavailable.")
}

func writePastVenueUnavailable(w http.ResponseWriter) {
	firebaseauth.WriteError(w, http.StatusServiceUnavailable, "venue_unavailable", "Past Meet Venue data is temporarily unavailable.")
}

func writeCurrentReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, currentmeetcache.ErrUnavailable) || errors.Is(err, currentmeetcache.ErrRetired) {
		writeCurrentUnavailable(w)
		return
	}
	firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to read current Meets.")
}

// groupVoteStream follows the votes of several Meets in one Group so a page
// needs one long-lived connection however many Meets it shows.
func (e *Endpoint) groupVoteStream(w http.ResponseWriter, r *http.Request) {
	if e.Voting == nil || e.Reader == nil || e.Groups == nil || e.Profiles == nil || e.Cursors == nil || e.VotingHub == nil || e.VotingReady == nil {
		w.Header().Set("Retry-After", "1")
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Voting snapshots are temporarily unavailable.")
		return
	}
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	groupID := r.PathValue("group_id")
	meetIDs, ok := streamedVotingMeetIDs(r.URL.Query()["meet_id"])
	if !ok {
		firebaseauth.WriteError(w, http.StatusBadRequest, "invalid_request",
			fmt.Sprintf("Supply between 1 and %d distinct, non-empty meet_id values.", maxStreamedVotingMeets))
		return
	}
	viewKeys := make([]string, len(meetIDs))
	for index, meetID := range meetIDs {
		viewKeys[index] = "voting:" + meetID
	}
	stream := &sse.Handler{
		Hub: e.VotingHub, Ready: e.VotingReady,
		ViewKeys: viewKeys, AuthorizationScope: "meet-votes-group:" + groupID,
		UID: principal.UID, EventName: "voting_snapshots",
		SnapshotFailureStatus: http.StatusServiceUnavailable,
		Authorize: func(ctx context.Context) (bool, int) {
			allowed, err := e.Groups.CanRead(ctx, currentUID(ctx), groupID)
			if err != nil {
				return false, http.StatusServiceUnavailable
			}
			if !allowed {
				return false, http.StatusNotFound
			}
			for _, meetID := range meetIDs {
				meetSnapshot, err := e.Reader.Get(ctx, meetID)
				if errors.Is(err, meetcache.ErrNotFound) {
					return false, http.StatusNotFound
				}
				if err != nil {
					return false, http.StatusServiceUnavailable
				}
				if meetSnapshot.Projection.GroupID != groupID {
					return false, http.StatusNotFound
				}
			}
			return true, http.StatusNotFound
		},
		Snapshot: func(ctx context.Context, cursor sse.CursorInput) (sse.ViewSnapshot, error) {
			response := groupVotingSnapshotResponse{Meets: make([]meetVotingSnapshotResponse, 0, len(meetIDs))}
			// The minimum keeps any change newer than the oldest Meet snapshot pending.
			var sequence int64 = -1
			for _, meetID := range meetIDs {
				meetSnapshot, err := e.Reader.Get(ctx, meetID)
				if err != nil {
					return sse.ViewSnapshot{}, err
				}
				if meetSnapshot.Projection.GroupID != groupID {
					return sse.ViewSnapshot{}, meetcache.ErrNotFound
				}
				votes, err := e.Voting.Get(ctx, meetID)
				if err != nil {
					return sse.ViewSnapshot{}, err
				}
				voting := e.votingResponse(ctx, meetSnapshot.Projection, votes, principal.UID)
				response.Meets = append(response.Meets, meetVotingSnapshotResponse{
					MeetID: meetID, Options: voting.Options,
					SelectedOptionIDs: voting.SelectedOptionIDs, VoteRevision: voting.VoteRevision,
				})
				if sequence < 0 || votes.Sequence < sequence {
					sequence = votes.Sequence
				}
			}
			if cursor.Supplied {
				_, _ = e.Cursors.Validate(cursor.Value, sse.CursorExpectation{
					Stream: "group-voting-v1", Resource: groupID, Generation: "group-voting-v1", HighWater: sequence,
				})
			}
			token, err := e.Cursors.Encode(sse.CursorClaims{
				Stream: "group-voting-v1", Resource: groupID, Generation: "group-voting-v1", Sequence: sequence,
			})
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			response.Cursor = token
			encoded, err := json.Marshal(response)
			if err != nil {
				return sse.ViewSnapshot{}, err
			}
			return sse.ViewSnapshot{Data: encoded, Cursor: token, Sequence: sequence}, nil
		},
	}
	stream.ServeHTTP(w, r)
}

func streamedVotingMeetIDs(values []string) ([]string, bool) {
	if len(values) == 0 || len(values) > maxStreamedVotingMeets {
		return nil, false
	}
	meetIDs := append([]string(nil), values...)
	sort.Strings(meetIDs)
	for index, meetID := range meetIDs {
		if meetID == "" || (index > 0 && meetIDs[index-1] == meetID) {
			return nil, false
		}
	}
	return meetIDs, true
}

func (e *Endpoint) votes(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Voting == nil || e.Reader == nil || e.Groups == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Voting snapshots are temporarily unavailable.")
		return
	}
	meetSnapshot, err := e.Reader.Get(r.Context(), r.PathValue("meet_id"))
	if errors.Is(err, meetcache.ErrNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Meet details are temporarily unavailable.")
		return
	}
	allowed, err := e.Groups.CanRead(r.Context(), principal.UID, meetSnapshot.Projection.GroupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
		return
	}
	votes, err := e.Voting.Get(r.Context(), meetSnapshot.Projection.ID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Voting snapshots are temporarily unavailable.")
		return
	}
	response := e.votingResponse(r.Context(), meetSnapshot.Projection, votes, principal.UID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func (e *Endpoint) votingResponse(ctx context.Context, meet meetcache.Projection, votes votecache.Snapshot, uid string) votingSnapshotResponse {
	optionIDs := append([]string(nil), meet.CandidateVenueIDs...)
	optionIDs = append(optionIDs, "any")
	sort.Strings(optionIDs)
	optionUsers := make(map[string]map[string]struct{}, len(optionIDs))
	allUserIDs := make(map[string]struct{})
	for _, optionID := range optionIDs {
		uniqueUsers := make(map[string]struct{})
		for _, userID := range votes.Votes[optionID] {
			if userID != "" {
				uniqueUsers[userID] = struct{}{}
				allUserIDs[userID] = struct{}{}
			}
		}
		optionUsers[optionID] = uniqueUsers
	}
	visibleUsers := make(map[string]votecache.VoterProfile)
	if e.Profiles != nil && len(allUserIDs) > 0 {
		userIDs := make([]string, 0, len(allUserIDs))
		for userID := range allUserIDs {
			userIDs = append(userIDs, userID)
		}
		sort.Strings(userIDs)
		visibleUsers = e.Profiles.VisibleProfiles(ctx, userIDs)
	}
	selectedOptionIDs := make([]string, 0)
	for optionID, userIDs := range votes.Votes {
		for _, userID := range userIDs {
			if userID == uid {
				selectedOptionIDs = append(selectedOptionIDs, optionID)
				break
			}
		}
	}
	sort.Strings(selectedOptionIDs)
	options := make([]votingOptionResponse, 0, len(optionIDs))
	for _, optionID := range optionIDs {
		uniqueUsers := optionUsers[optionID]
		voterUIDs := make([]string, 0, len(uniqueUsers))
		for userID := range uniqueUsers {
			if _, ok := visibleUsers[userID]; ok {
				voterUIDs = append(voterUIDs, userID)
			}
		}
		sort.Strings(voterUIDs)
		voters := make([]voterSummary, 0, len(voterUIDs))
		for _, userID := range voterUIDs {
			profile := visibleUsers[userID]
			voters = append(voters, voterSummary{ID: profile.ID, Name: profile.Name, PhotoURL: profile.PhotoURL})
		}
		options = append(options, votingOptionResponse{ID: optionID, Total: len(uniqueUsers), AnonymousCount: len(uniqueUsers) - len(voters), Voters: voters})
	}
	var revisionPointer *string
	if votes.Revision != nil {
		revisionText := votes.Revision.UTC().Format(time.RFC3339Nano)
		revisionPointer = &revisionText
	}
	return votingSnapshotResponse{Options: options, SelectedOptionIDs: selectedOptionIDs, VoteRevision: revisionPointer}
}

func (e *Endpoint) get(w http.ResponseWriter, r *http.Request) {
	principal, ok := firebaseauth.FromContext(r.Context())
	if !ok {
		firebaseauth.WriteError(w, http.StatusUnauthorized, "unauthenticated", "A valid sign-in token is required.")
		return
	}
	if e.Reader == nil || e.Groups == nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Meet details are temporarily unavailable.")
		return
	}
	snapshot, err := e.Reader.Get(r.Context(), r.PathValue("meet_id"))
	if errors.Is(err, meetcache.ErrNotFound) {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
		return
	}
	if errors.Is(err, meetcache.ErrUnavailable) {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "projection_unavailable", "Meet details are temporarily unavailable.")
		return
	}
	if err != nil {
		firebaseauth.WriteError(w, http.StatusInternalServerError, "internal_error", "Unable to read Meet details.")
		return
	}
	allowed, err := e.Groups.CanRead(r.Context(), principal.UID, snapshot.Projection.GroupID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "authorization_unavailable", "Meet access could not be verified.")
		return
	}
	if !allowed {
		firebaseauth.WriteError(w, http.StatusNotFound, "not_found", "The requested Meet was not found.")
		return
	}
	projection := snapshot.Projection
	selectedVenue, err := e.selectedVenueResponse(r.Context(), projection.SelectedVenueID)
	if err != nil {
		firebaseauth.WriteError(w, http.StatusServiceUnavailable, "venue_unavailable", "Meet Venue data is temporarily unavailable.")
		return
	}
	response := meetResponse{
		ID:                projection.ID,
		GroupID:           projection.GroupID,
		Date:              projection.Date,
		VotingComplete:    projection.VotingComplete,
		Venue:             selectedVenue,
		CandidateVenueIDs: projection.CandidateVenueIDs,
		RestaurantID:      optionalValue(projection.RestaurantID),
		RestaurantTime:    optionalValue(projection.RestaurantTime),
		PreviousVenueIDs:  projection.PreviousVenueIDs,
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

func optionalValue(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
