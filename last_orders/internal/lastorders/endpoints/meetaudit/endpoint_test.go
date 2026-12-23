package meetaudit

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/firebaseauth"
)

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (firebaseauth.Principal, error) {
	return firebaseauth.Principal{UID: "verified-admin"}, nil
}

type testAdmins bool

func (admins testAdmins) IsGlobalAdmin(context.Context, string) (bool, error) {
	return bool(admins), nil
}

type memoryStore struct {
	mu       sync.Mutex
	current  []Entry
	filters  []Filter
	watchers map[int]func([]Entry)
	nextID   int
}

func (store *memoryStore) Watch(ctx context.Context, filter Filter, update func([]Entry)) error {
	store.mu.Lock()
	store.filters = append(store.filters, filter)
	store.nextID++
	watchID := store.nextID
	if store.watchers == nil {
		store.watchers = make(map[int]func([]Entry))
	}
	store.watchers[watchID] = update
	current := append([]Entry{}, store.current...)
	store.mu.Unlock()
	update(current)

	<-ctx.Done()
	store.mu.Lock()
	delete(store.watchers, watchID)
	store.mu.Unlock()
	return ctx.Err()
}

func (store *memoryStore) publish(entries []Entry) {
	store.mu.Lock()
	store.current = append([]Entry{}, entries...)
	watchers := make([]func([]Entry), 0, len(store.watchers))
	for _, update := range store.watchers {
		watchers = append(watchers, update)
	}
	store.mu.Unlock()
	for _, update := range watchers {
		update(append([]Entry{}, entries...))
	}
}

func (store *memoryStore) lastFilter() Filter {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.filters[len(store.filters)-1]
}

func TestMeetActionAuditStreamRequiresGlobalAdministrator(t *testing.T) {
	for _, test := range []struct {
		name          string
		authorization string
		admin         bool
		wantStatus    int
	}{
		{name: "unauthenticated", wantStatus: http.StatusUnauthorized},
		{name: "non-admin", authorization: "Bearer token", wantStatus: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &memoryStore{}
			endpoint := &Endpoint{Admins: testAdmins(test.admin), Store: store}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			request := httptest.NewRequest(http.MethodGet, endpointPath, nil)
			if test.authorization != "" {
				request.Header.Set("Authorization", test.authorization)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if len(store.filters) != 0 {
				t.Fatalf("unauthorised request started %d audit watches", len(store.filters))
			}
		})
	}
}

func TestCatalogueAuditStreamRequiresGlobalAdministrator(t *testing.T) {
	store := &memoryStore{}
	endpoint := &Endpoint{Admins: testAdmins(false), Store: store, Catalogue: true}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, "/api/admin/catalogue-action-audit/stream", nil)
	request.Header.Set("Authorization", "Bearer token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || len(store.filters) != 0 {
		t.Fatalf("status=%d watches=%d, want forbidden without watching", response.Code, len(store.filters))
	}
}

func TestMeetActionAuditStreamPreservesWindowBoundariesAndLimits(t *testing.T) {
	now := time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		window string
		days   time.Duration
		limit  int
	}{
		{window: "days:1", days: 24 * time.Hour, limit: 50},
		{window: "days:7", days: 7 * 24 * time.Hour, limit: 50},
		{window: "days:30", days: 30 * 24 * time.Hour, limit: 50},
		{window: "days:90", days: 90 * 24 * time.Hour, limit: 50},
		{window: "entries:10", limit: 10},
		{window: "entries:50", limit: 50},
		{window: "entries:100", limit: 100},
	} {
		t.Run(test.window, func(t *testing.T) {
			store := &memoryStore{}
			endpoint := &Endpoint{Admins: testAdmins(true), Store: store, Now: func() time.Time { return now }}
			mux := http.NewServeMux()
			endpoint.Register(mux, testVerifier{})
			server := httptest.NewServer(mux)
			defer server.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+endpointPath+"?window="+test.window, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer token")
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(response.Body)
				response.Body.Close()
				t.Fatalf("status=%d, want HTTP 200: %s", response.StatusCode, body)
			}
			readSSEFrame(t, response.Body)
			filter := store.lastFilter()
			if filter.Limit != test.limit {
				t.Errorf("limit=%d, want %d", filter.Limit, test.limit)
			}
			if test.days == 0 {
				if filter.Since != nil {
					t.Errorf("count window cutoff=%v, want none", filter.Since)
				}
			} else if filter.Since == nil || !filter.Since.Equal(now.Add(-test.days)) {
				t.Errorf("cutoff=%v, want inclusive boundary %v", filter.Since, now.Add(-test.days))
			}
			cancel()
			response.Body.Close()
		})
	}
}

func TestMeetActionAuditStreamSendsLiveSnapshotsAndRecoversOnReconnect(t *testing.T) {
	first := Entry{ID: "record-1", At: time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC), ActionType: "create", MeetID: "meet-1", ActorUID: "admin", MeetDate: "2026-12-10"}
	second := Entry{ID: "record-2", At: time.Date(2026, 12, 4, 11, 1, 0, 0, time.UTC), ActionType: "complete", MeetID: "meet-1", ActorUID: "backend:auto", MeetDate: "2026-12-10"}
	store := &memoryStore{current: []Entry{first}}
	endpoint := &Endpoint{Admins: testAdmins(true), Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	server := httptest.NewServer(mux)
	defer server.Close()

	firstContext, cancelFirst := context.WithCancel(context.Background())
	firstResponse := openAuditStream(t, server, firstContext)
	firstFrame := readSSEFrame(t, firstResponse.Body)
	if !strings.Contains(firstFrame, `"id":"record-1"`) || !strings.Contains(firstFrame, `"meet_id":"meet-1"`) || strings.Contains(firstFrame, `"pollId"`) {
		t.Fatalf("initial API event does not contain the expected allowlisted Meet record: %s", firstFrame)
	}
	store.publish([]Entry{second, first})
	liveFrame := readSSEFrame(t, firstResponse.Body)
	if !strings.Contains(liveFrame, `"id":"record-2"`) {
		t.Fatalf("live update did not replace the audit snapshot: %s", liveFrame)
	}
	cancelFirst()
	firstResponse.Body.Close()

	secondContext, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondResponse := openAuditStream(t, server, secondContext)
	reconnectedFrame := readSSEFrame(t, secondResponse.Body)
	secondResponse.Body.Close()
	cancelSecond()
	if !strings.Contains(reconnectedFrame, `"id":"record-2"`) || !strings.Contains(reconnectedFrame, `"id":"record-1"`) {
		t.Fatalf("reconnected stream did not send the full current snapshot: %s", reconnectedFrame)
	}
}

func openAuditStream(t *testing.T, server *httptest.Server, ctx context.Context) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+endpointPath+"?window=entries:10", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer token")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("status=%d, want HTTP 200: %s", response.StatusCode, body)
	}
	return response
}

func readSSEFrame(t *testing.T, body io.Reader) string {
	t.Helper()
	reader := bufio.NewReader(body)
	var frame strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE frame: %v", err)
		}
		if line == "\n" {
			return frame.String()
		}
		frame.WriteString(line)
	}
}

func TestMeetActionAuditStreamRejectsUnsupportedWindow(t *testing.T) {
	endpoint := &Endpoint{Admins: testAdmins(true), Store: &memoryStore{}}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, endpointPath+"?window=entries:500", nil)
	request.Header.Set("Authorization", "Bearer token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_query") {
		t.Fatalf("unsupported window response=%d %s", response.Code, response.Body.String())
	}
}

func TestMeetActionAuditStreamUnauthorizedStoreNeverLeaksData(t *testing.T) {
	store := &memoryStore{}
	endpoint := &Endpoint{Admins: testAdmins(false), Store: store}
	mux := http.NewServeMux()
	endpoint.Register(mux, testVerifier{})
	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("%s?window=entries:10", endpointPath), nil)
	request.Header.Set("Authorization", "Bearer token")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if strings.Contains(response.Body.String(), "entries") || len(store.filters) != 0 {
		t.Fatalf("unauthorized response leaked audit data or opened a watch: %s", response.Body.String())
	}
}
