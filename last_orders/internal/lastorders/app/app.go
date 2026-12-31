package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"cellar/pkg/cellar"
	publicsqlite "cellar/pkg/sqlite"
	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/apicors"
	"last_orders/internal/lastorders/components/attendancecache"
	"last_orders/internal/lastorders/components/attendancestats"
	"last_orders/internal/lastorders/components/autopopulate"
	"last_orders/internal/lastorders/components/chatcache"
	"last_orders/internal/lastorders/components/completionactions"
	"last_orders/internal/lastorders/components/currentmeetcache"
	"last_orders/internal/lastorders/components/diagnosticsconfig"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/firebaseidempotency"
	"last_orders/internal/lastorders/components/groupcache"
	"last_orders/internal/lastorders/components/idempotency"
	"last_orders/internal/lastorders/components/listenerscope"
	"last_orders/internal/lastorders/components/meetcache"
	"last_orders/internal/lastorders/components/notificationprofile"
	"last_orders/internal/lastorders/components/pastmeets"
	"last_orders/internal/lastorders/components/pushsources"
	"last_orders/internal/lastorders/components/ratelimit"
	"last_orders/internal/lastorders/components/recurrence"
	"last_orders/internal/lastorders/components/sse"
	venuecache "last_orders/internal/lastorders/components/venuecache"
	"last_orders/internal/lastorders/components/votecache"
	"last_orders/internal/lastorders/components/winningstats"
	admindeletelistener "last_orders/internal/lastorders/database/listeners/admindelete"
	autocompletelistener "last_orders/internal/lastorders/database/listeners/autocomplete"
	chatmessagelistener "last_orders/internal/lastorders/database/listeners/chatmessages"
	completedpolllistener "last_orders/internal/lastorders/database/listeners/completedpolls"
	eventvenuelistener "last_orders/internal/lastorders/database/listeners/eventvenues"
	groupcachelistener "last_orders/internal/lastorders/database/listeners/groupcache"
	newpolllistener "last_orders/internal/lastorders/database/listeners/newpolls"
	notificationmirrorlistener "last_orders/internal/lastorders/database/listeners/notificationmirror"
	notificationprofilelistener "last_orders/internal/lastorders/database/listeners/notificationprofile"
	pushtestlistener "last_orders/internal/lastorders/database/listeners/pushtest"
	roleauthorizationlistener "last_orders/internal/lastorders/database/listeners/roleauthorization"
	testemaillistener "last_orders/internal/lastorders/database/listeners/testemail"
	venuecachelistener "last_orders/internal/lastorders/database/listeners/venuecache"
	accountcleanupendpoint "last_orders/internal/lastorders/endpoints/accountcleanup"
	accountdataendpoint "last_orders/internal/lastorders/endpoints/accountdata"
	chatendpoint "last_orders/internal/lastorders/endpoints/chat"
	deletionrequestsendpoint "last_orders/internal/lastorders/endpoints/deletionrequests"
	diagnosticsconfigendpoint "last_orders/internal/lastorders/endpoints/diagnosticsconfig"
	emailhistoryendpoint "last_orders/internal/lastorders/endpoints/emailhistory"
	groupsendpoint "last_orders/internal/lastorders/endpoints/groups"
	landlordinternal "last_orders/internal/lastorders/endpoints/landlordinternal"
	locationsendpoint "last_orders/internal/lastorders/endpoints/locations"
	logendpoint "last_orders/internal/lastorders/endpoints/log"
	meetauditendpoint "last_orders/internal/lastorders/endpoints/meetaudit"
	meetsendpoint "last_orders/internal/lastorders/endpoints/meets"
	permissionsendpoint "last_orders/internal/lastorders/endpoints/permissions"
	pingendpoint "last_orders/internal/lastorders/endpoints/ping"
	pushdiagnosticendpoint "last_orders/internal/lastorders/endpoints/pushdiagnostic"
	testemailendpoint "last_orders/internal/lastorders/endpoints/testemail"
	venuesendpoint "last_orders/internal/lastorders/endpoints/venues"
	versionendpoint "last_orders/internal/lastorders/endpoints/version"
	admindeleteplugin "last_orders/internal/lastorders/plugins/admindelete"
	autocompleteplugin "last_orders/internal/lastorders/plugins/autocomplete"
	emailplugin "last_orders/internal/lastorders/plugins/email"
	"last_orders/internal/lastorders/plugins/polls"
	pushplugin "last_orders/internal/lastorders/plugins/push"
	"last_orders/internal/lastorders/plugins/pushevents"
	recurrenceplugin "last_orders/internal/lastorders/plugins/recurrence"
	testemailplugin "last_orders/internal/lastorders/plugins/testemail"
	admindeletesvc "last_orders/internal/lastorders/services/admindelete"
	"last_orders/internal/lastorders/services/attendancecleanup"
	autocompletesvc "last_orders/internal/lastorders/services/autocomplete"
	logsvc "last_orders/internal/lastorders/services/log"
	meetwritesvc "last_orders/internal/lastorders/services/meetwrite"
	"last_orders/internal/lastorders/services/messagecleanup"
	"last_orders/internal/lastorders/services/pushendpointcleanup"
	"last_orders/internal/lastorders/services/votecleanup"
	"last_orders/internal/lastorders/truths"

	"cloud.google.com/go/firestore"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
	"google.golang.org/grpc"

	_ "modernc.org/sqlite"
)

// RecurrenceService is the recurrence surface the application requires. It is the
// union of what app.New and its downstream consumers need, and is satisfied by
// *recurrence.Service.
type RecurrenceService interface {
	Location() *time.Location
	Today() time.Time
	AdvanceStaleEvent(ctx context.Context, eventID string) error
	CreateMeetForEventOccurrence(ctx context.Context, eventID, occurrenceDate string) error
}

type systemApplicationClock struct{}

func (systemApplicationClock) Now() time.Time {
	return time.Now()
}

type applicationDateClock struct {
	clock    cellar.Clock
	location *time.Location
}

func attendanceMemberAuthorizer(authorizer meetsendpoint.GroupAuthorizer) meetsendpoint.GroupMemberAuthorizer {
	memberAuthorizer, _ := authorizer.(meetsendpoint.GroupMemberAuthorizer)
	return memberAuthorizer
}

func (clock applicationDateClock) Today() time.Time {
	return clock.clock.Now().In(clock.location)
}

type Config struct {
	// Component selects all, landlord, or handpump. Empty is the combined mode.
	Component            string
	DBPath               string
	PollDelay            time.Duration
	ShutdownDrainTimeout time.Duration
	Logger               *slog.Logger
	// Clock supplies application time; nil defaults to system time.
	Clock               cellar.Clock
	FirestoreProjectID  string
	FirestoreForceIPv4  bool
	FirebaseCredentials *google.Credentials
	EnableFirestore     bool
	// PollsSince (YYYY-MM-DD) is persisted in Firestore and may only move forward.
	// If empty on first startup, the oldest poll date is used, or today's app date when no polls exist.
	PollsSince        string
	IdempotencyRemote firebaseidempotency.Remote
	// CompletionActions is the durable completed-poll action history shared with Python.
	CompletionActions       completionactions.Store
	EventReevaluateEvery    time.Duration
	AdminDeleteEnabled      bool
	AdminDeleteDryRun       bool
	EnableRealAuthDelete    bool
	AdminDeleteEvaluateOnce bool
	StartupComponentChecks  []func(*basestore.Store) error
	// HTTPAddr is the address to serve HTTP endpoints on. An empty value disables HTTP entirely.
	HTTPAddr string
	// InternalHTTPAddr is Landlord's private service listener. Empty selects a
	// loopback ephemeral listener in combined mode or :8080 for Landlord mode.
	InternalHTTPAddr       string
	LandlordInternalURL    string
	InternalAPIToken       string
	AuthProjectID          string
	AuthVerifier           firebaseauth.Verifier
	AllowAuthEmulator      bool
	AllowedAPIOrigins      []string
	AllowedAPIPreviewSites []string
	// CursorSigningKey is the raw key used to sign public API resumption cursors.
	// Production normally supplies LAST_ORDERS_CURSOR_HMAC_KEY instead.
	CursorSigningKey []byte
	// EmailClient selects the provider used for durable email delivery.
	EmailClient emailplugin.ClientKind
	// Email contains provider credentials and options. EmailClient remains as a
	// compatibility shortcut for callers that only need to select a client kind.
	Email             emailplugin.Options
	DiagnosticsSource diagnosticsconfig.Source
	// Push configures Web Push delivery.
	Push            pushplugin.Options
	EmailDailyLimit int
	PushDailyLimit  int

	// External collaborators. Each is optional; when nil it is built from the
	// Firestore client, and construction fails if Firestore is disabled.
	RecurrenceService         RecurrenceService
	VenueSource               venuecache.Source
	GroupSource               groupcache.Source
	VotingSource              votecache.Source
	AttendanceSource          attendancecache.Source
	NotificationProfileSource notificationprofile.Source
	EventVenueSource          eventvenuelistener.Source
	NewPollSource             newpolllistener.Source
	CompletedPollSource       completedpolllistener.Source
	AutocompleteSource        autocompletesvc.Source
	PushSources               pushsources.Source
	ChatMessageSource         chatmessagelistener.Source
	ChatCacheSource           chatcache.Source
	PushTestSource            pushtestlistener.Source
	NotificationMirrorSource  notificationmirrorlistener.Source
	TestEmailSource           testemaillistener.Source
	AdminDeleteSource         admindeletelistener.Source
	AdminDeleteRepository     admindeletesvc.Repository
	AdminDeleteAuthClient     admindeletesvc.AuthClient
	// TestEmailTokens limits diagnostics test emails; defaults to TestEmailDailyLimit per day.
	TestEmailTokens ratelimit.TokenSource
}

// TestEmailDailyLimit is the default number of diagnostics test emails per day.
const TestEmailDailyLimit = 10

const (
	EmailDailyLimit = 100
	PushDailyLimit  = 1000
)

type App struct {
	logger                      *slog.Logger
	clock                       cellar.Clock
	baseStore                   *basestore.Store
	cellarStore                 cellar.Store
	idempotencyStore            *firebaseidempotency.Store
	recurrenceService           RecurrenceService
	venueCacheStore             *venuecache.Store
	venueCacheService           *venuecache.Service
	meetCacheService            *meetcache.Service
	votingCacheService          *votecache.Service
	votingProfileReader         *votecache.ProfileReader
	attendanceCacheService      *attendancecache.Service
	attendanceProfileReader     *attendancecache.ProfileReader
	currentMeetCacheService     *currentmeetcache.Service
	groupCacheStore             *groupcache.Store
	groupCacheService           *groupcache.Service
	notificationProfileStore    *notificationprofile.Store
	notificationProfileService  *notificationprofile.Service
	firestoreClient             *firestore.Client
	cellarRuntime               *cellar.Cellar
	emailPlugin                 *emailplugin.Plugin
	pushPlugin                  *pushplugin.Plugin
	diagnosticsConfiguration    *diagnosticsconfig.Service
	autoCompleteListener        *autocompletelistener.Listener
	autoCompleteReconciler      *autocompletelistener.ScheduleReconciler
	eventVenueListener          *eventvenuelistener.Listener
	newPollListener             *newpolllistener.Listener
	completedPollListener       *completedpolllistener.Listener
	chatMessageListener         *chatmessagelistener.Listener
	pushTestListener            *pushtestlistener.Listener
	testEmailListener           *testemaillistener.Listener
	testEmailTokens             ratelimit.TokenSource
	adminDeleteListener         *admindeletelistener.Listener
	adminDeleteEvaluateOnce     bool
	adminDeleteDryRun           bool
	notificationMirrorListener  *notificationmirrorlistener.Listener
	venueCacheListener          *venuecachelistener.Listener
	groupCacheListener          *groupcachelistener.Listener
	roleAuthorizationListener   *roleauthorizationlistener.Listener
	groupCacheStartMu           sync.Mutex
	groupCacheStarted           bool
	venueStreamHub              *sse.Hub
	venueCursorCodec            *sse.CursorCodec
	chatCursorCodec             *sse.CursorCodec
	votingStreamHub             *sse.Hub
	votingStreamReady           chan struct{}
	chatCacheStore              *chatcache.Store
	chatCacheService            *chatcache.Service
	chatStreamHub               *sse.Hub
	chatStreamReady             chan struct{}
	notificationProfileListener *notificationprofilelistener.Listener
	httpServer                  *http.Server
	httpListener                net.Listener
	internalHTTPServer          *http.Server
	internalHTTPListener        net.Listener
	component                   string
	shutdownDrainTimeout        time.Duration
	claimGate                   *firebaseidempotency.ClaimGate
	periodicTimers              []*cellar.Timer
	runCancel                   context.CancelFunc
	runDone                     chan struct{}
	runMu                       sync.Mutex
	workAdmissionMu             sync.RWMutex
	acceptingWork               bool
}

// New constructs an application using a background context for startup.
func New(cfg Config) (application *App, err error) {
	return NewWithContext(context.Background(), cfg)
}

func startupContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("app startup: %w", err)
	}
	return nil
}

// NewWithContext constructs an application using ctx for startup operations.
func NewWithContext(ctx context.Context, cfg Config) (application *App, err error) {
	if err := startupContextError(ctx); err != nil {
		return nil, err
	}
	if cfg.Component == "" {
		cfg.Component = "all"
	}
	switch cfg.Component {
	case "all", "landlord", "handpump":
	default:
		return nil, fmt.Errorf("unknown component %q", cfg.Component)
	}
	if cfg.Component == "landlord" {
		cfg.HTTPAddr = ""
		if cfg.InternalHTTPAddr == "" {
			cfg.InternalHTTPAddr = ":8080"
		}
	}
	if cfg.Component == "all" && cfg.HTTPAddr != "" && cfg.InternalHTTPAddr == "" {
		cfg.InternalHTTPAddr = "127.0.0.1:0"
	}
	if cfg.Component == "all" && cfg.HTTPAddr == "" {
		cfg.InternalHTTPAddr = ""
	}
	if cfg.Component == "handpump" {
		cfg.InternalHTTPAddr = ""
		if cfg.LandlordInternalURL == "" {
			return nil, fmt.Errorf("landlord internal URL is required in handpump mode")
		}
		parsed, err := url.Parse(cfg.LandlordInternalURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("landlord internal URL must be an http(s) base URL without credentials, query, or fragment")
		}
	}
	if cfg.ShutdownDrainTimeout < 0 {
		return nil, fmt.Errorf("shutdown drain timeout must not be negative")
	}
	if cfg.InternalAPIToken == "" && cfg.Component != "all" {
		return nil, fmt.Errorf("LANDLORD_INTERNAL_TOKEN is required for separate component mode")
	}
	if cfg.Component != "all" && len(cfg.InternalAPIToken) < 32 {
		return nil, fmt.Errorf("LANDLORD_INTERNAL_TOKEN must contain at least 32 characters")
	}
	if cfg.InternalAPIToken == "" {
		randomToken := make([]byte, 32)
		if _, err := rand.Read(randomToken); err != nil {
			return nil, fmt.Errorf("generate local internal API token: %w", err)
		}
		cfg.InternalAPIToken = hex.EncodeToString(randomToken)
	}
	if cfg.DBPath == "" {
		return nil, fmt.Errorf("db path is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Clock == nil {
		cfg.Clock = systemApplicationClock{}
	}
	if cfg.EmailDailyLimit < 0 || cfg.PushDailyLimit < 0 {
		return nil, fmt.Errorf("daily send limits must be positive")
	}
	if cfg.EmailDailyLimit == 0 {
		cfg.EmailDailyLimit = EmailDailyLimit
	}
	if cfg.PushDailyLimit == 0 {
		cfg.PushDailyLimit = PushDailyLimit
	}
	if cfg.AdminDeleteEvaluateOnce && !cfg.AdminDeleteEnabled {
		return nil, fmt.Errorf("admin-delete evaluation requires ENABLE_ADMIN_DELETE_REQUESTS")
	}
	if cfg.PollDelay <= 0 {
		cfg.PollDelay = 50 * time.Millisecond
	}
	if cfg.EnableFirestore && cfg.FirestoreProjectID == "" {
		cfg.FirestoreProjectID = "last-orders-emulator"
	}
	var firebaseOptions []option.ClientOption
	if cfg.FirebaseCredentials != nil {
		firebaseOptions = append(firebaseOptions, option.WithCredentials(cfg.FirebaseCredentials))
	}
	if cfg.HTTPAddr != "" {
		if err := firebaseauth.CheckEmulator(cfg.AllowAuthEmulator); err != nil {
			return nil, err
		}
		if cfg.AuthVerifier == nil {
			cfg.AuthVerifier, err = firebaseauth.New(ctx, cfg.AuthProjectID, cfg.AllowAuthEmulator, firebaseOptions...)
			if err != nil {
				return nil, err
			}
		}
		if cfg.AllowedAPIOrigins == nil {
			cfg.AllowedAPIOrigins = []string{"http://localhost:3000", "http://127.0.0.1:3000"}
		}
	}

	db, err := sql.Open("sqlite", sqliteDSN(cfg.DBPath))
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}
	cleanup := newCleanupStack()
	cleanup.Add(db.Close)
	defer func() {
		if application == nil {
			cleanup.Run()
		}
	}()

	baseStore, err := basestore.New(db)
	if err != nil {
		return nil, err
	}
	// Replace the previous cleanup stack with a new one for the baseStore and subsequent resources.
	cleanup = newCleanupStack()
	cleanup.Add(baseStore.Close)
	cellarStore, err := publicsqlite.NewStore(baseStore.DB(), nil)
	if err != nil {
		return nil, fmt.Errorf("init cellar store: %w", err)
	}

	var firestoreClient *firestore.Client
	if cfg.EnableFirestore {
		firestoreOptions := firebaseOptions
		if os.Getenv("FIRESTORE_EMULATOR_HOST") != "" {
			firestoreOptions = nil
		} else if cfg.FirestoreForceIPv4 {
			firestoreOptions = append(firestoreOptions, option.WithGRPCDialOption(grpc.WithContextDialer(dialFirestoreIPv4)))
			cfg.Logger.Info("forcing Firestore gRPC connections to IPv4", "network", "tcp4")
		}
		firestoreClient, err = firestore.NewClient(ctx, cfg.FirestoreProjectID, firestoreOptions...)
		if err != nil {
			return nil, fmt.Errorf("init firestore client: %w", err)
		}
		cleanup.Add(firestoreClient.Close)
	}

	// Projection stores are SQLite-backed and always constructible; only their
	// upstream sources need resolving.
	venueCacheStore, err := venuecache.New(baseStore)
	if err != nil {
		return nil, fmt.Errorf("init venue cache store: %w", err)
	}
	notificationProfileStore, err := notificationprofile.New(baseStore)
	if err != nil {
		return nil, fmt.Errorf("init notification profile store: %w", err)
	}
	venueSource := cfg.VenueSource
	if venueSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("venue source is required: supply Config.VenueSource or enable firestore")
		}
		venueSource, err = venuecache.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	venueCacheService, err := venuecache.NewService(venueCacheStore, venueSource, cfg.Logger)
	if err != nil {
		return nil, err
	}
	venueStreamHub := sse.NewHub()
	votingStreamHub := sse.NewHub()
	chatStreamHub := sse.NewHub()
	votingStreamReady := make(chan struct{})
	chatStreamReady := make(chan struct{})
	close(votingStreamReady)
	close(chatStreamReady)
	var chatCacheStore *chatcache.Store
	var chatCacheService *chatcache.Service
	if firestoreClient != nil && cfg.Component != "landlord" {
		chatCacheStore, err = chatcache.NewStore(baseStore)
		if err != nil {
			return nil, fmt.Errorf("init chat cache store: %w", err)
		}
		chatSource := cfg.ChatCacheSource
		if chatSource == nil {
			chatSource, err = chatcache.NewFirestoreSource(firestoreClient)
			if err != nil {
				return nil, err
			}
		}
		chatCacheService, err = chatcache.NewService(chatCacheStore, chatSource, chatStreamHub, cfg.Logger, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
	}
	var meetCacheService *meetcache.Service
	var votingCacheService *votecache.Service
	var votingProfileReader *votecache.ProfileReader
	var attendanceCacheService *attendancecache.Service
	var attendanceProfileReader *attendancecache.ProfileReader
	if firestoreClient != nil && cfg.Component != "landlord" {
		meetCacheStore, err := meetcache.NewStore(baseStore)
		if err != nil {
			return nil, fmt.Errorf("init Meet cache store: %w", err)
		}
		meetSource, err := meetcache.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
		meetCacheService, err = meetcache.NewServiceWithHubs(meetCacheStore, meetSource, cfg.Logger, cfg.Clock.Now, votingStreamHub, venueStreamHub, chatStreamHub)
		if err != nil {
			return nil, err
		}
		votingCacheStore, err := votecache.NewStore(baseStore)
		if err != nil {
			return nil, fmt.Errorf("init voting cache store: %w", err)
		}
		votingSource := cfg.VotingSource
		if votingSource == nil {
			votingSource, err = votecache.NewFirestoreSource(firestoreClient)
			if err != nil {
				return nil, err
			}
		}
		votingCacheService, err = votecache.NewServiceWithHub(votingCacheStore, votingSource, votingStreamHub, cfg.Logger, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
		votingProfileReader, err = votecache.NewFirestoreProfileReader(firestoreClient)
		if err != nil {
			return nil, err
		}
		attendanceCacheStore, err := attendancecache.NewStore(baseStore)
		if err != nil {
			return nil, fmt.Errorf("init attendance cache store: %w", err)
		}
		attendanceSource := cfg.AttendanceSource
		if attendanceSource == nil {
			attendanceSource, err = attendancecache.NewFirestoreSource(firestoreClient)
			if err != nil {
				return nil, err
			}
		}
		attendanceCacheService, err = attendancecache.NewServiceWithHub(attendanceCacheStore, attendanceSource, venueStreamHub, cfg.Logger, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
		attendanceProfileReader, err = attendancecache.NewFirestoreProfileReader(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	var currentMeetCacheService *currentmeetcache.Service
	if firestoreClient != nil && cfg.Component != "landlord" {
		currentMeetCacheStore, err := currentmeetcache.NewStore(baseStore)
		if err != nil {
			return nil, fmt.Errorf("init current-Meets cache store: %w", err)
		}
		currentMeetSource, err := currentmeetcache.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
		currentMeetCacheService, err = currentmeetcache.NewServiceWithVenueResolver(currentMeetCacheStore, currentMeetSource, venueCacheStore, venueCacheService, venueStreamHub, cfg.Logger, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
	}
	venueCacheListener, err := venuecachelistener.New(venueCacheService, venueCacheStore, cfg.Logger, venueStreamHub)
	if err != nil {
		return nil, err
	}
	if currentMeetCacheService != nil {
		venueCacheListener.SetSourceFailureHandler(currentMeetCacheService.VenueSourceUnavailable)
		venueCacheListener.SetSourceRecoveryHandler(currentMeetCacheService.VenueSourceRecovered)
		venueCacheListener.SetCommittedChangeHandler(func(ctx context.Context, venueIDs []string) {
			currentMeetCacheService.NotifyVenueChanges(ctx, venueIDs)
		})
	}
	groupCacheStore, err := groupcache.NewStore(baseStore)
	if err != nil {
		return nil, fmt.Errorf("init Group cache store: %w", err)
	}
	groupSource := cfg.GroupSource
	if groupSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("group source is required: supply Config.GroupSource or enable firestore")
		}
		groupSource, err = groupcache.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	groupCacheService, err := groupcache.NewService(groupCacheStore, groupSource)
	if err != nil {
		return nil, err
	}
	groupCacheListener, err := groupcachelistener.New(groupCacheService, groupCacheStore, cfg.Logger, venueStreamHub)
	if err != nil {
		return nil, err
	}

	notificationProfileSource := cfg.NotificationProfileSource
	if notificationProfileSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("notification profile source is required: supply Config.NotificationProfileSource or enable firestore")
		}
		notificationProfileSource, err = notificationprofile.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	notificationProfileService, err := notificationprofile.NewService(notificationProfileStore, notificationProfileSource, cfg.Logger)
	if err != nil {
		return nil, err
	}
	notificationProfileListener, err := notificationprofilelistener.NewWithHubs(notificationProfileService, notificationProfileStore, cfg.Logger, votingStreamHub, venueStreamHub)
	if err != nil {
		return nil, err
	}

	if cfg.Component == "handpump" {
		cellarRuntime := cellar.New(cellarStore, cellar.Config{PollDelay: cfg.PollDelay, Clock: cfg.Clock})
		var periodicTimers []*cellar.Timer
		housekeepingTimer, err := registerOnDemandProjectionHousekeeping(cellarRuntime, cfg.Clock, cfg.Logger, projectionExpirySweeps(
			meetCacheService, votingCacheService, attendanceCacheService, currentMeetCacheService, chatCacheService,
		))
		if err != nil {
			return nil, err
		}
		if housekeepingTimer != nil {
			periodicTimers = append(periodicTimers, housekeepingTimer)
		}
		if firestoreClient != nil {
			orphanEndpointTimer, err := registerOrphanPushEndpointHousekeeping(cellarRuntime, cfg.Logger, func(ctx context.Context) (int, error) {
				return pushendpointcleanup.SweepOrphaned(ctx, firestoreClient)
			})
			if err != nil {
				return nil, err
			}
			periodicTimers = append(periodicTimers, orphanEndpointTimer)
		}
		if currentMeetCacheService != nil {
			midnightTimer, err := registerCurrentMeetProjectionMidnightRetirement(cellarRuntime, currentMeetCacheService, cfg.Logger)
			if err != nil {
				return nil, err
			}
			periodicTimers = append(periodicTimers, midnightTimer)
		}
		application = &App{
			logger:                      cfg.Logger,
			clock:                       cfg.Clock,
			baseStore:                   baseStore,
			cellarStore:                 cellarStore,
			cellarRuntime:               cellarRuntime,
			firestoreClient:             firestoreClient,
			venueCacheStore:             venueCacheStore,
			venueCacheService:           venueCacheService,
			meetCacheService:            meetCacheService,
			votingCacheService:          votingCacheService,
			votingProfileReader:         votingProfileReader,
			attendanceCacheService:      attendanceCacheService,
			attendanceProfileReader:     attendanceProfileReader,
			currentMeetCacheService:     currentMeetCacheService,
			groupCacheStore:             groupCacheStore,
			groupCacheService:           groupCacheService,
			notificationProfileStore:    notificationProfileStore,
			notificationProfileService:  notificationProfileService,
			chatCacheStore:              chatCacheStore,
			chatCacheService:            chatCacheService,
			chatStreamHub:               chatStreamHub,
			chatStreamReady:             chatStreamReady,
			venueCacheListener:          venueCacheListener,
			venueStreamHub:              venueStreamHub,
			votingStreamHub:             votingStreamHub,
			votingStreamReady:           votingStreamReady,
			groupCacheListener:          groupCacheListener,
			notificationProfileListener: notificationProfileListener,
			periodicTimers:              periodicTimers,
			component:                   cfg.Component,
		}
		historyClient := &landlordinternal.EmailHistoryClient{BaseURL: cfg.LandlordInternalURL, Token: cfg.InternalAPIToken}
		diagnosticClient := &landlordinternal.PushDiagnosticClient{BaseURL: cfg.LandlordInternalURL, Token: cfg.InternalAPIToken}
		if err := configurePublicHTTP(application, cfg, historyClient, diagnosticClient); err != nil {
			application = nil
			return nil, err
		}
		if err := startupContextError(ctx); err != nil {
			return nil, err
		}
		cleanup = nil
		return application, nil
	}

	emailOptions := cfg.Email
	if emailOptions.Client == "" {
		emailOptions.Client = cfg.EmailClient
	}
	if emailOptions.Logger == nil {
		emailOptions.Logger = cfg.Logger
	}
	diagnosticsSource := cfg.DiagnosticsSource
	if diagnosticsSource == nil && firestoreClient != nil {
		diagnosticsSource = diagnosticsconfig.FirestoreSource(firestoreClient)
	}
	var diagnosticsConfiguration *diagnosticsconfig.Service
	if diagnosticsSource != nil {
		diagnosticsConfiguration = diagnosticsconfig.New(diagnosticsSource, cfg.Logger)
		emailOptions.NotificationSettings = diagnosticsConfiguration.Snapshot
	}
	emailOptions.Now = cfg.Clock.Now
	pushOptions := cfg.Push
	if pushOptions.Logger == nil {
		pushOptions.Logger = cfg.Logger
	}
	pushOptions.Now = cfg.Clock.Now
	if diagnosticsConfiguration != nil {
		pushOptions.NotificationSettings = diagnosticsConfiguration.Snapshot
	}
	recurrenceService := cfg.RecurrenceService
	if recurrenceService == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("recurrence service is required: supply Config.RecurrenceService or enable firestore")
		}
		concrete, err := recurrence.NewServiceWithClock(firestoreClient, cfg.Logger, venueCacheService, groupCacheService, cfg.Clock)
		if err != nil || concrete == nil {
			return nil, fmt.Errorf("init recurrence service: %w", err)
		}
		recurrenceService = concrete
	}

	if emailOptions.Tokens == nil {
		emailOptions.Tokens, err = ratelimit.NewWithClock("email.send", cfg.EmailDailyLimit, recurrenceService.Location(), func() {
			cfg.Logger.Warn("rate limit exhausted", "source", "email.send", "maximum", cfg.EmailDailyLimit)
		}, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
	}
	if pushOptions.Tokens == nil {
		pushOptions.Tokens, err = ratelimit.NewWithClock("push.send", cfg.PushDailyLimit, recurrenceService.Location(), func() {
			cfg.Logger.Warn("rate limit exhausted", "source", "push.send", "maximum", cfg.PushDailyLimit)
		}, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
	}
	emailPlugin, err := emailplugin.New(baseStore.DB(), emailOptions)
	if err != nil {
		return nil, fmt.Errorf("init email plugin: %w", err)
	}
	pushPlugin, err := pushplugin.New(baseStore.DB(), notificationProfileService, pushOptions)
	if err != nil {
		return nil, fmt.Errorf("init push plugin: %w", err)
	}

	eventVenueSource := cfg.EventVenueSource
	if eventVenueSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("event venue source is required: supply Config.EventVenueSource or enable firestore")
		}
		eventVenueSource, err = eventvenuelistener.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	var pollsSince string
	needsPollScope := cfg.NewPollSource == nil || cfg.CompletedPollSource == nil || cfg.ChatMessageSource == nil ||
		(cfg.AutocompleteSource == nil && firestoreClient != nil)
	if needsPollScope {
		if firestoreClient == nil {
			return nil, fmt.Errorf("poll and chat message sources are required: supply them in Config or enable firestore")
		}
		scope, err := listenerscope.NewFirestoreStore(firestoreClient, "listener_state", "last_orders")
		if err != nil {
			return nil, err
		}
		resolveCtx, cancelResolve := context.WithTimeout(ctx, 30*time.Second)
		fallbackDate := cfg.Clock.Now().In(recurrenceService.Location()).Format(time.DateOnly)
		pollsSince, err = scope.ResolvePollsSince(resolveCtx, cfg.PollsSince, fallbackDate)
		cancelResolve()
		if err != nil {
			return nil, fmt.Errorf("resolve polls since: %w", err)
		}
		cfg.Logger.Info("listener scope resolved", "polls_since", pollsSince)
	}

	autocompleteSource := cfg.AutocompleteSource
	if autocompleteSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("autocomplete source is required: supply Config.AutocompleteSource or enable firestore")
		}
		autocompleteSource, err = autocompletesvc.NewFirestoreSource(firestoreClient, pollsSince)
		if err != nil {
			return nil, err
		}
	}

	newPollSource := cfg.NewPollSource
	if newPollSource == nil {
		newPollSource, err = newpolllistener.NewFirestoreSource(firestoreClient, pollsSince)
		if err != nil {
			return nil, err
		}
	}

	completedPollSource := cfg.CompletedPollSource
	if completedPollSource == nil {
		completedPollSource, err = completedpolllistener.NewFirestoreSource(firestoreClient, pollsSince)
		if err != nil {
			return nil, err
		}
	}

	pushSources := cfg.PushSources
	if pushSources == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("push sources are required: supply Config.PushSources or enable firestore")
		}
		pushSources, err = pushsources.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	chatMessageSource := cfg.ChatMessageSource
	if chatMessageSource == nil {
		messagesSince, err := time.ParseInLocation(time.DateOnly, pollsSince, recurrenceService.Location())
		if err != nil {
			return nil, fmt.Errorf("parse polls since: %w", err)
		}
		chatMessageSource, err = chatmessagelistener.NewFirestoreSource(firestoreClient, messagesSince)
		if err != nil {
			return nil, err
		}
	}

	pushTestSource := cfg.PushTestSource
	if pushTestSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("push test source is required: supply Config.PushTestSource or enable firestore")
		}
		pushTestSource, err = pushtestlistener.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	notificationMirrorSource := cfg.NotificationMirrorSource
	if notificationMirrorSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("notification mirror source is required: supply Config.NotificationMirrorSource or enable firestore")
		}
		notificationMirrorSource, err = notificationmirrorlistener.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	testEmailSource := cfg.TestEmailSource
	if testEmailSource == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("test email source is required: supply Config.TestEmailSource or enable firestore")
		}
		testEmailSource, err = testemaillistener.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	adminDeleteSource := cfg.AdminDeleteSource
	if adminDeleteSource == nil && firestoreClient != nil {
		adminDeleteSource, err = admindeletelistener.NewFirestoreSource(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	adminDeleteRepository := cfg.AdminDeleteRepository
	if adminDeleteRepository == nil && firestoreClient != nil {
		adminDeleteRepository, err = admindeletesvc.NewFirestoreRepository(firestoreClient)
		if err != nil {
			return nil, err
		}
	}
	if cfg.AdminDeleteEnabled && adminDeleteSource == nil {
		return nil, fmt.Errorf("admin-delete source is required when admin delete is enabled")
	}
	if cfg.AdminDeleteEnabled && adminDeleteRepository == nil {
		return nil, fmt.Errorf("admin-delete repository is required when admin delete is enabled")
	}
	var adminDeleteEvaluator *admindeletesvc.Evaluator
	if adminDeleteRepository != nil {
		adminDeleteAuth := cfg.AdminDeleteAuthClient
		if cfg.AdminDeleteEnabled && !cfg.AdminDeleteDryRun && cfg.EnableRealAuthDelete && adminDeleteAuth == nil {
			adminDeleteAuth, err = admindeletesvc.NewFirebaseAuthClient(ctx, cfg.AuthProjectID, cfg.AllowAuthEmulator, firebaseOptions...)
			if err != nil {
				return nil, err
			}
		}
		var voteCleaner admindeletesvc.VoteCleaner
		var attendanceCleaner admindeletesvc.VoteCleaner
		if firestoreClient != nil {
			voteCleaner, err = votecleanup.NewFirestoreCleaner(firestoreClient)
			if err != nil {
				return nil, err
			}
			attendanceCleaner, err = attendancecleanup.NewFirestoreCleaner(firestoreClient)
			if err != nil {
				return nil, err
			}
		}
		adminDeleteEvaluator, err = admindeletesvc.New(admindeletesvc.Options{
			Enabled:              cfg.AdminDeleteEnabled,
			DryRun:               cfg.AdminDeleteDryRun,
			EnableRealAuthDelete: cfg.EnableRealAuthDelete,
			Repository:           adminDeleteRepository,
			Auth:                 adminDeleteAuth,
			VoteCleaner:          voteCleaner,
			AttendanceCleaner:    attendanceCleaner,
			Logger:               cfg.Logger,
			Now:                  cfg.Clock.Now,
		})
		if err != nil {
			return nil, err
		}
	}

	testEmailTokens := cfg.TestEmailTokens
	if testEmailTokens == nil {
		logger := cfg.Logger
		testEmailTokens, err = ratelimit.NewWithClock("email.test", TestEmailDailyLimit, recurrenceService.Location(), func() {
			logger.Warn("test email daily limit exhausted", "source", "email.test", "limit", TestEmailDailyLimit)
		}, cfg.Clock.Now)
		if err != nil {
			return nil, err
		}
	}

	if cfg.IdempotencyRemote == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("idempotency remote is required: enable firestore or supply Config.IdempotencyRemote")
		}
		cfg.IdempotencyRemote, err = firebaseidempotency.NewFirestoreRemote(firestoreClient, "listener_state", "last_orders")
		if err != nil {
			return nil, err
		}
	}

	if cfg.CompletionActions == nil {
		if firestoreClient == nil {
			return nil, fmt.Errorf("completion actions are required: enable firestore or supply Config.CompletionActions")
		}
		cfg.CompletionActions, err = completionactions.NewFirestoreStore(firestoreClient)
		if err != nil {
			return nil, err
		}
	}

	idempotencyStore, err := firebaseidempotency.New(baseStore)
	if err != nil {
		return nil, err
	}
	claimGate := &firebaseidempotency.ClaimGate{}
	localIdempotencyStore, err := idempotency.New(baseStore)
	if err != nil {
		return nil, err
	}

	for _, check := range cfg.StartupComponentChecks {
		if check == nil {
			continue
		}
		if err := check(baseStore); err != nil {
			return nil, fmt.Errorf("startup component check failed: %w", err)
		}
	}
	if err := startupContextError(ctx); err != nil {
		return nil, err
	}

	truths.PollOpenedRegistry.Register(polls.HandlerPollOpened)
	truths.PollOpenedRegistry.Register(polls.HandlerPollOpenedEmail)
	truths.PollOpenedRegistry.Register(polls.HandlerPollOpenedPush)
	truths.PollCompletedRegistry.Register(polls.HandlerPollCompleted)
	truths.PollCompletedRegistry.Register(polls.HandlerPollCompletedEmail)
	truths.PollCompletedRegistry.Register(polls.HandlerPollCompletedPush)
	truths.PollManualCompletionRequiredRegistry.Register(polls.HandlerManualCompletionNeedPush)
	truths.ChatMessagePostedRegistry.Register(pushevents.HandlerChatPush)
	truths.PushTestRequestedRegistry.Register(pushevents.HandlerPushTest)
	truths.TestEmailRequestedRegistry.Register(testemailplugin.HandlerTestEmail)
	truths.EventVenueObservedRegistry.Register(recurrenceplugin.HandlerEvaluateEventVenue)
	truths.StaleEventRegistry.Register(recurrenceplugin.HandlerStaleEvent)
	truths.CreateMeetForEventOccurrenceRegistry.Register(recurrenceplugin.HandlerCreateMeetForEventOccurrence)
	truths.LogMessageRegistry.Register(logsvc.HandlerLogMessage)
	autocompleteplugin.Register()
	admindeleteplugin.Register()

	cellarRuntime := cellar.New(cellarStore, cellar.Config{PollDelay: cfg.PollDelay, Clock: cfg.Clock})
	var onDemandProjectionTimer *cellar.Timer
	if cfg.Component != "landlord" {
		onDemandProjectionTimer, err = registerOnDemandProjectionHousekeeping(cellarRuntime, cfg.Clock, cfg.Logger, projectionExpirySweeps(
			meetCacheService, votingCacheService, attendanceCacheService, currentMeetCacheService, chatCacheService,
		))
		if err != nil {
			return nil, err
		}
	}
	var currentMeetMidnightTimer *cellar.Timer
	if currentMeetCacheService != nil {
		currentMeetMidnightTimer, err = registerCurrentMeetProjectionMidnightRetirement(cellarRuntime, currentMeetCacheService, cfg.Logger)
		if err != nil {
			return nil, err
		}
	}
	if err := registerTruthFanouts(cellarRuntime); err != nil {
		return nil, err
	}
	if adminDeleteEvaluator != nil {
		if err := admindeleteplugin.RegisterHandlers(cellarRuntime, adminDeleteEvaluator, admindeletesvc.PersistenceHandler{
			Repository: adminDeleteRepository,
			Logger:     cfg.Logger,
			DryRun:     cfg.AdminDeleteDryRun,
			Now:        cfg.Clock.Now,
		}); err != nil {
			return nil, fmt.Errorf("register admin-delete handlers: %w", err)
		}
	}
	if err := emailPlugin.Register(cellarRuntime); err != nil {
		return nil, fmt.Errorf("register email plugin: %w", err)
	}
	if err := pushPlugin.Register(cellarRuntime); err != nil {
		return nil, fmt.Errorf("register push plugin: %w", err)
	}
	// FIXME this should probably be in a table
	if err := cellarRuntime.Register(polls.HandlerPollOpened, polls.PollOpenedHandler{Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerPollOpenedEmail, polls.PollOpenedEmailHandler{
		Actions: cfg.CompletionActions, Recipients: notificationProfileService,
		BaseURL: pushPlugin.BaseURL(), Logger: cfg.Logger,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerPollOpenedPush, polls.PollOpenedPushHandler{
		Actions:   cfg.CompletionActions,
		Endpoints: notificationProfileService,
		Push:      pushPlugin,
		Logger:    cfg.Logger,
		Now:       cfg.Clock.Now,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerPollCompleted, polls.PollCompletedHandler{Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerPollCompletedEmail, polls.PollCompletedEmailHandler{
		Actions:    cfg.CompletionActions,
		Venues:     venueCacheService,
		Recipients: notificationProfileService,
		BaseURL:    pushPlugin.BaseURL(),
		Logger:     cfg.Logger,
		Now:        cfg.Clock.Now,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerCompletionMarked, polls.CompletionMarkedHandler{Actions: cfg.CompletionActions}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerPollCompletedPush, polls.PollCompletedPushHandler{
		Actions:   cfg.CompletionActions,
		Venues:    venueCacheService,
		Endpoints: notificationProfileService,
		Push:      pushPlugin,
		Logger:    cfg.Logger,
		Now:       cfg.Clock.Now,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(polls.HandlerManualCompletionNeedPush, polls.ManualCompletionPushHandler{
		Completers: pushSources,
		Endpoints:  notificationProfileService,
		Push:       pushPlugin,
		Now:        cfg.Clock.Now,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(pushevents.HandlerChatPush, pushevents.ChatPushHandler{Source: pushSources, Profiles: notificationProfileService, Push: pushPlugin, Now: cfg.Clock.Now}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(pushevents.HandlerChatProcessed, pushevents.ChatProcessedHandler{Source: pushSources, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(pushevents.HandlerPushTest, pushevents.PushTestHandler{Source: pushSources, Profiles: notificationProfileService, Push: pushPlugin, Now: cfg.Clock.Now}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(pushevents.HandlerPushTestCompleted, pushevents.PushTestCompletedHandler{Source: pushSources, Push: pushPlugin}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(testemailplugin.HandlerTestEmail, testemailplugin.Handler{Tokens: testEmailTokens, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(testemailplugin.HandlerTestEmailAcked, testemailplugin.AckedHandler{Acks: testEmailSource}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(firebaseidempotency.HandlerCheck, adminDeleteDryRunGate{dryRun: cfg.AdminDeleteDryRun, clock: cfg.Clock, next: firebaseidempotency.CheckHandler{Store: idempotencyStore, Remote: cfg.IdempotencyRemote, Logger: cfg.Logger}}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(firebaseidempotency.HandlerPopulateRemote, adminDeleteDryRunGate{dryRun: cfg.AdminDeleteDryRun, clock: cfg.Clock, next: firebaseidempotency.PopulateRemoteHandler{Remote: cfg.IdempotencyRemote, Gate: claimGate, Store: idempotencyStore, Logger: cfg.Logger}}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(firebaseidempotency.HandlerReleaseRemote, firebaseidempotency.ReleaseRemoteHandler{Remote: cfg.IdempotencyRemote, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(firebaseidempotency.HandlerEmitTruth, adminDeleteDryRunGate{dryRun: cfg.AdminDeleteDryRun, clock: cfg.Clock, next: firebaseidempotency.EmitTruthHandler{Logger: cfg.Logger}}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(idempotency.HandlerCheck, idempotency.CheckHandler{Store: localIdempotencyStore, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(logsvc.HandlerLogMessage, logsvc.Handler{Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(autocompletesvc.HandlerDailyCompatibility, autocompletesvc.DailyCompatibilityHandler{}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(autocompletesvc.HandlerDiscovery, autocompletesvc.DiscoveryHandler{Source: autocompleteSource, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(autocompletesvc.HandlerCandidate, autocompletesvc.CandidateHandler{Source: autocompleteSource, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(autocompletesvc.HandlerClose, autocompletesvc.CloseHandler{Source: autocompleteSource, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(autocompletesvc.HandlerAmbiguous, autocompletesvc.AmbiguousHandler{Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(recurrenceplugin.HandlerEvaluateEventVenue, recurrenceplugin.EvaluateEventVenueHandler{
		Store: cellarStore, Location: recurrenceService.Location(), ClaimGate: claimGate,
		ClaimCache: idempotencyStore, ClaimListener: eventvenuelistener.EventVenueObservedListener,
		Logger: cfg.Logger,
	}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(recurrenceplugin.HandlerStaleEvent, recurrenceplugin.StaleEventHandler{Service: recurrenceService, Logger: cfg.Logger}); err != nil {
		return nil, err
	}
	if err := cellarRuntime.Register(recurrenceplugin.HandlerCreateMeetForEventOccurrence, recurrenceplugin.CreateMeetForEventOccurrenceHandler{Service: recurrenceService, Logger: cfg.Logger}); err != nil {
		return nil, err
	}

	autoCompleteListener, err := autocompletelistener.New(cellarStore, cfg.Logger)
	if err != nil {
		return nil, err
	}
	autoCompleteTimerRuntime, err := autocompletelistener.NewCellarTimerRuntime(cellarRuntime, func(ctx context.Context, groupID string, occurrence time.Time, timezone string) error {
		return autoCompleteListener.RunOnce(ctx, string(autocompletelistener.TimerNameForGroup(groupID)), groupID, occurrence, timezone)
	})
	if err != nil {
		return nil, err
	}
	autoCompleteReconciler, err := autocompletelistener.NewScheduleReconciler(autoCompleteTimerRuntime)
	if err != nil {
		return nil, err
	}

	eventVenueListener, err := eventvenuelistener.New(eventvenuelistener.Config{
		Store:              cellarStore,
		Clock:              applicationDateClock{clock: cfg.Clock, location: recurrenceService.Location()},
		Source:             eventVenueSource,
		VenueCache:         venueCacheService,
		ReevaluateInterval: cfg.EventReevaluateEvery,
		Logger:             cfg.Logger,
	})
	if err != nil {
		return nil, err
	}

	reevaluateTimer, err := cellar.NewTimer(eventvenuelistener.TimerName, cellar.TimerConfig{
		Interval: eventVenueListener.Interval(),
		Mode:     cellar.TimerFixedRate,
	}, func(ctx context.Context) error {
		return eventVenueListener.ReevaluateOnce(ctx)
	})
	if err != nil {
		return nil, err
	}
	if err := reevaluateTimer.Register(cellarRuntime); err != nil {
		return nil, err
	}
	if !cfg.AdminDeleteEvaluateOnce {
		if _, err := reevaluateTimer.Schedule(cellarRuntime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
			return nil, err
		}
	}
	periodicTimers := []*cellar.Timer{reevaluateTimer}
	if onDemandProjectionTimer != nil {
		periodicTimers = append(periodicTimers, onDemandProjectionTimer)
	}
	if currentMeetMidnightTimer != nil {
		periodicTimers = append(periodicTimers, currentMeetMidnightTimer)
	}

	newPollListener, err := newpolllistener.New(newpolllistener.Config{
		Source: newPollSource,
		Store:  cellarStore,
		Logger: cfg.Logger,
	})
	if err != nil {
		return nil, err
	}

	completedPollListener, err := completedpolllistener.New(completedpolllistener.Config{
		Source: completedPollSource,
		Store:  cellarStore,
		Logger: cfg.Logger,
	})
	if err != nil {
		return nil, err
	}

	var adminDeleteListener *admindeletelistener.Listener
	if adminDeleteSource != nil {
		adminDeleteListener, err = admindeletelistener.New(admindeletelistener.Config{
			Source:     adminDeleteSource,
			Store:      cellarStore,
			Enabled:    cfg.AdminDeleteEnabled,
			RealDelete: !cfg.AdminDeleteDryRun && cfg.EnableRealAuthDelete,
			DryRun:     cfg.AdminDeleteDryRun,
			Logger:     cfg.Logger,
		})
		if err != nil {
			return nil, err
		}
	}

	chatMessageListener, err := chatmessagelistener.New(chatMessageSource, cellarStore, cfg.Logger)
	if err != nil {
		return nil, err
	}

	pushTestListener, err := pushtestlistener.New(pushTestSource, cellarStore, cfg.Logger)
	if err != nil {
		return nil, err
	}

	testEmailListener, err := testemaillistener.New(testEmailSource, cellarStore, cfg.Logger)
	if err != nil {
		return nil, err
	}

	notificationMirrorListener, err := notificationmirrorlistener.New(notificationmirrorlistener.Config{
		Source: notificationMirrorSource,
		Logger: cfg.Logger,
	})
	if err != nil {
		return nil, err
	}

	application = &App{
		logger:                      cfg.Logger,
		clock:                       cfg.Clock,
		baseStore:                   baseStore,
		cellarStore:                 cellarStore,
		idempotencyStore:            idempotencyStore,
		recurrenceService:           recurrenceService,
		venueCacheStore:             venueCacheStore,
		venueCacheService:           venueCacheService,
		meetCacheService:            meetCacheService,
		votingCacheService:          votingCacheService,
		votingProfileReader:         votingProfileReader,
		attendanceCacheService:      attendanceCacheService,
		attendanceProfileReader:     attendanceProfileReader,
		currentMeetCacheService:     currentMeetCacheService,
		groupCacheStore:             groupCacheStore,
		groupCacheService:           groupCacheService,
		notificationProfileStore:    notificationProfileStore,
		notificationProfileService:  notificationProfileService,
		chatCacheStore:              chatCacheStore,
		chatCacheService:            chatCacheService,
		chatStreamHub:               chatStreamHub,
		chatStreamReady:             chatStreamReady,
		firestoreClient:             firestoreClient,
		cellarRuntime:               cellarRuntime,
		testEmailTokens:             testEmailTokens,
		emailPlugin:                 emailPlugin,
		pushPlugin:                  pushPlugin,
		diagnosticsConfiguration:    diagnosticsConfiguration,
		autoCompleteListener:        autoCompleteListener,
		autoCompleteReconciler:      autoCompleteReconciler,
		eventVenueListener:          eventVenueListener,
		newPollListener:             newPollListener,
		completedPollListener:       completedPollListener,
		chatMessageListener:         chatMessageListener,
		pushTestListener:            pushTestListener,
		testEmailListener:           testEmailListener,
		adminDeleteListener:         adminDeleteListener,
		adminDeleteEvaluateOnce:     cfg.AdminDeleteEvaluateOnce,
		adminDeleteDryRun:           cfg.AdminDeleteDryRun,
		component:                   cfg.Component,
		shutdownDrainTimeout:        cfg.ShutdownDrainTimeout,
		claimGate:                   claimGate,
		periodicTimers:              periodicTimers,
		acceptingWork:               true,
		notificationMirrorListener:  notificationMirrorListener,
		venueCacheListener:          venueCacheListener,
		groupCacheListener:          groupCacheListener,
		venueStreamHub:              venueStreamHub,
		votingStreamHub:             votingStreamHub,
		votingStreamReady:           votingStreamReady,
		notificationProfileListener: notificationProfileListener,
	}

	if cfg.InternalHTTPAddr != "" {
		internalListener, err := net.Listen("tcp", cfg.InternalHTTPAddr)
		if err != nil {
			return nil, fmt.Errorf("listen for Landlord internal API on %q: %w", cfg.InternalHTTPAddr, err)
		}
		internalMux := http.NewServeMux()
		internalMux.Handle("POST "+landlordinternal.EmailHistoryPath, landlordinternal.EmailHistoryHandler{Store: emailPlugin, Token: cfg.InternalAPIToken})
		internalMux.Handle("POST "+landlordinternal.PushDiagnosticPath, landlordinternal.PushDiagnosticHandler{
			Sender: pushdiagnosticendpoint.Service{Profiles: application.notificationProfileService, Provider: application.pushPlugin},
			Token:  cfg.InternalAPIToken,
		})
		internalMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte("ok"))
		})
		application.internalHTTPListener = internalListener
		application.internalHTTPServer = &http.Server{Handler: internalMux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 70 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 * 1024}
		cleanup.Add(internalListener.Close)
	}

	if cfg.HTTPAddr != "" {
		if cfg.Component == "all" && application.internalHTTPListener == nil {
			return nil, fmt.Errorf("combined mode requires Landlord internal listener")
		}
		landlordURL := cfg.LandlordInternalURL
		if cfg.Component == "all" {
			landlordURL = "http://" + application.internalHTTPListener.Addr().String()
		}
		historyClient := &landlordinternal.EmailHistoryClient{BaseURL: landlordURL, Token: cfg.InternalAPIToken}
		diagnosticClient := &landlordinternal.PushDiagnosticClient{BaseURL: landlordURL, Token: cfg.InternalAPIToken}
		if err := configurePublicHTTP(application, cfg, historyClient, diagnosticClient); err != nil {
			return nil, err
		}
	}

	if err := startupContextError(ctx); err != nil {
		return nil, err
	}
	cleanup = nil
	return application, nil
}

func configurePublicHTTP(application *App, cfg Config, history emailhistoryendpoint.ProgressReader, diagnostic pushdiagnosticendpoint.DiagnosticSender) error {
	if cfg.HTTPAddr == "" {
		return nil
	}
	key := cfg.CursorSigningKey
	if len(key) == 0 {
		venueCursorSecret := os.Getenv("LAST_ORDERS_CURSOR_HMAC_KEY")
		if venueCursorSecret == "" {
			return fmt.Errorf("LAST_ORDERS_CURSOR_HMAC_KEY is required when the public API is enabled")
		}
		var err error
		key, err = sse.ParseCursorKey(venueCursorSecret)
		if err != nil {
			return fmt.Errorf("parse venue stream cursor key: %w", err)
		}
	}
	codec, err := sse.NewCursorCodec(key)
	if err != nil {
		return err
	}
	application.venueCursorCodec = codec
	application.chatCursorCodec = codec

	apiMux := http.NewServeMux()
	authenticated := func(handler http.Handler) http.Handler { return firebaseauth.Middleware(cfg.AuthVerifier, handler) }
	apiMux.Handle("POST /api/ping", authenticated(&pingendpoint.Endpoint{Logger: cfg.Logger}))
	apiMux.Handle("POST /api/email-history", authenticated(&emailhistoryendpoint.Endpoint{Store: history, Logger: cfg.Logger}))
	if application.emailPlugin != nil && application.notificationProfileService != nil {
		(&testemailendpoint.Endpoint{Service: &testemailendpoint.ServiceImpl{
			Runtime:  application.cellarRuntime,
			Profiles: application.notificationProfileService,
			Store:    application.emailPlugin,
			Tokens:   application.testEmailTokens,
		}}).Register(apiMux, cfg.AuthVerifier)
	}
	(&pushdiagnosticendpoint.Endpoint{
		Admins: pushdiagnosticendpoint.FirestoreAdmins{Client: application.firestoreClient},
		Sender: diagnostic,
	}).Register(apiMux, cfg.AuthVerifier)
	var diagnosticsConfigStore diagnosticsconfigendpoint.Store
	if application.firestoreClient != nil {
		diagnosticsConfigStore, err = diagnosticsconfig.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return fmt.Errorf("init diagnostics configuration store: %w", err)
		}
	}
	(&diagnosticsconfigendpoint.Endpoint{
		Admins: pushdiagnosticendpoint.FirestoreAdmins{Client: application.firestoreClient},
		Store:  diagnosticsConfigStore,
	}).Register(apiMux, cfg.AuthVerifier)
	(&meetauditendpoint.Endpoint{
		Admins: pushdiagnosticendpoint.FirestoreAdmins{Client: application.firestoreClient},
		Store:  meetauditendpoint.FirestoreStore{Client: application.firestoreClient},
	}).Register(apiMux, cfg.AuthVerifier)
	(&meetauditendpoint.Endpoint{
		Admins:    pushdiagnosticendpoint.FirestoreAdmins{Client: application.firestoreClient},
		Store:     meetauditendpoint.FirestoreStore{Client: application.firestoreClient, Catalogue: true},
		Catalogue: true,
	}).Register(apiMux, cfg.AuthVerifier)
	apiMux.Handle("GET /api/version", versionendpoint.Endpoint{})
	groupEndpoint := &groupsendpoint.Endpoint{Reader: application.groupCacheService, Auth: cfg.AuthVerifier}
	if application.firestoreClient != nil {
		settingsStore, err := groupsendpoint.NewFirestoreSettingsStore(application.firestoreClient)
		if err != nil {
			return fmt.Errorf("init Group settings store: %w", err)
		}
		groupEndpoint.Settings = settingsStore
	}
	groupEndpoint.Register(apiMux)
	if application.firestoreClient != nil {
		roleStore, err := permissionsendpoint.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return fmt.Errorf("init role permissions store: %w", err)
		}
		(&permissionsendpoint.Endpoint{
			Store: roleStore, Grants: roleStore,
			Admins: pushdiagnosticendpoint.FirestoreAdmins{Client: application.firestoreClient},
		}).Register(apiMux, cfg.AuthVerifier)
		locationStore, err := locationsendpoint.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return fmt.Errorf("init Locations store: %w", err)
		}
		(&locationsendpoint.Endpoint{Store: locationStore, Auth: cfg.AuthVerifier}).Register(apiMux)
		chatAuthorizer, err := chatendpoint.NewFirestoreAuthorizer(application.firestoreClient)
		if err != nil {
			return err
		}
		chatProfiles, err := chatendpoint.NewFirestoreProfiles(application.firestoreClient)
		if err != nil {
			return err
		}
		chatMeets, err := chatendpoint.NewFirestoreMeets(application.firestoreClient)
		if err != nil {
			return err
		}
		chatWriter, err := chatendpoint.NewFirestoreWriter(application.firestoreClient)
		if err != nil {
			return err
		}
		chatHistory, err := chatendpoint.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return err
		}
		var pageReader chatendpoint.PageReader
		var streamAdmissions chatendpoint.StreamAdmissions
		if application.chatCacheService != nil {
			pageReader = application.chatCacheService
			streamAdmissions = application.chatCacheService
		}
		(&chatendpoint.Endpoint{Auth: cfg.AuthVerifier, Authorizer: chatAuthorizer, Profiles: chatProfiles, Meets: chatMeets, Writer: chatWriter, PageReader: pageReader, OlderReader: chatHistory, StreamAdmissions: streamAdmissions, Cursors: application.chatCursorCodec, Hub: application.chatStreamHub, Ready: application.chatStreamReady}).Register(apiMux)

		(&accountdataendpoint.Endpoint{Client: application.firestoreClient, Logger: cfg.Logger}).RegisterWithAuth(apiMux, cfg.AuthVerifier)
		deletionStore, err := deletionrequestsendpoint.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return err
		}
		(&deletionrequestsendpoint.Endpoint{Store: deletionStore, Auth: cfg.AuthVerifier}).Register(apiMux)
		voteCleaner, err := votecleanup.NewFirestoreCleaner(application.firestoreClient)
		if err != nil {
			return err
		}
		attendanceCleaner, err := attendancecleanup.NewFirestoreCleaner(application.firestoreClient)
		if err != nil {
			return err
		}
		messageCleaner, err := messagecleanup.NewFirestoreCleaner(application.firestoreClient)
		if err != nil {
			return err
		}
		(&accountcleanupendpoint.Endpoint{Cleaner: voteCleaner, AttendanceCleaner: attendanceCleaner, MessageCleaner: messageCleaner, Auth: cfg.AuthVerifier}).Register(apiMux)
	}
	editTokenCodec, err := venuesendpoint.NewEditTokenCodec(key)
	if err != nil {
		return fmt.Errorf("create venue edit token codec: %w", err)
	}
	deleteTokenCodec, err := venuesendpoint.NewDeleteTokenCodec(key)
	if err != nil {
		return fmt.Errorf("create venue delete token codec: %w", err)
	}
	venueEndpoint := &venuesendpoint.Endpoint{
		Reader: application.venueCacheService, Ready: application.venueCacheListener.Ready(),
		Hub: application.venueStreamHub, Cursors: application.venueCursorCodec,
		EditTokens: editTokenCodec, DeleteTokens: deleteTokenCodec, Auth: cfg.AuthVerifier,
		OnCommittedChange: func(ctx context.Context, venueID string) {
			if application.currentMeetCacheService != nil {
				application.currentMeetCacheService.NotifyVenueChanges(ctx, []string{venueID})
			}
		},
	}
	venueEndpoint.Register(apiMux)
	var groupAuthorizer meetsendpoint.GroupAuthorizer
	var meetWriter meetsendpoint.MeetWriter
	var detailedMeetWriter *meetwritesvc.Service
	var attendanceWriter meetsendpoint.AttendanceWriter
	var writeAuthorizer meetsendpoint.WriteAuthorizer
	var pastMeetsService *pastmeets.Service
	if application.firestoreClient != nil {
		groupAuthorizer, err = meetsendpoint.NewFirestoreGroupAuthorizer(application.firestoreClient)
		if err != nil {
			return err
		}
		invalidator, ok := groupAuthorizer.(interface {
			InvalidateGroup(string)
			InvalidateAllGroups()
			InvalidateGlobalAdmins()
		})
		if !ok {
			return fmt.Errorf("firestore Group authorizer does not support cache invalidation")
		}
		application.groupCacheListener.SetAuthorizationInvalidator(invalidator)
		groupEndpoint.Membership = groupsendpoint.NewFirestoreMembership(application.firestoreClient, invalidator.InvalidateGroup)
		roleSource, err := roleauthorizationlistener.NewFirestoreSource(application.firestoreClient)
		if err != nil {
			return err
		}
		application.roleAuthorizationListener, err = roleauthorizationlistener.New(roleSource, invalidator.InvalidateGlobalAdmins, cfg.Logger, application.venueStreamHub, application.chatStreamHub)
		if err != nil {
			return err
		}
		pastMeetsSource, err := pastmeets.NewFirestoreSource(application.firestoreClient)
		if err != nil {
			return err
		}
		pastMeetsService, err = pastmeets.NewService(pastMeetsSource, cfg.Clock.Now)
		if err != nil {
			return err
		}
		writer, err := meetwritesvc.New(application.firestoreClient)
		if err != nil {
			return err
		}
		meetWriter, attendanceWriter, detailedMeetWriter = writer, writer, writer
		writeAuthorizer, err = meetsendpoint.NewFirestoreWriteAuthorizer(application.firestoreClient)
		if err != nil {
			return err
		}
	}
	var attendanceStatisticsService *attendancestats.Service
	if application.firestoreClient != nil {
		attendanceStatisticsService, err = attendancestats.NewService(application.firestoreClient)
		if err != nil {
			return err
		}
	}
	var winningStatisticsService *winningstats.Service
	if application.firestoreClient != nil {
		winningStatisticsService, err = winningstats.New(application.firestoreClient, cfg.Clock.Now)
		if err != nil {
			return err
		}
	}
	var autopopulateService *autopopulate.Service
	if application.firestoreClient != nil {
		autopopulateService, err = autopopulate.New(application.firestoreClient, winningStatisticsService, cfg.Clock.Now)
		if err != nil {
			return err
		}
	}
	if application.firestoreClient != nil {
		chatStore, err := chatendpoint.NewFirestoreStore(application.firestoreClient)
		if err != nil {
			return err
		}
		(&chatendpoint.Endpoint{Auth: cfg.AuthVerifier, Authorizer: writeAuthorizer, Store: chatStore}).Register(apiMux)
	}
	(&meetsendpoint.Endpoint{
		Reader: application.meetCacheService, Venues: application.venueCacheService,
		Voting: application.votingCacheService, Profiles: application.votingProfileReader,
		AttendanceSnapshots: application.attendanceCacheService, AttendanceProfiles: application.attendanceProfileReader,
		Groups: groupAuthorizer, Auth: cfg.AuthVerifier,
		Members: attendanceMemberAuthorizer(groupAuthorizer), Attendance: attendanceWriter,
		Current: application.currentMeetCacheService, CurrentReady: application.venueCacheListener.Ready(),
		Open:       application.currentMeetCacheService,
		CurrentHub: application.venueStreamHub, Cursors: application.venueCursorCodec, Past: pastMeetsService,
		AttendanceHub: application.venueStreamHub, AttendanceReady: application.venueCacheListener.Ready(),
		Statistics:        attendanceStatisticsService,
		WinningStatistics: winningStatisticsService,
		Autopopulate:      autopopulateService,
		VotingHub:         application.votingStreamHub, VotingReady: application.votingStreamReady,
		Writer: meetWriter, DetailedWriter: detailedMeetWriter, WriteAccess: writeAuthorizer,
	}).Register(apiMux)
	apiHandler, err := apicors.Wrap(cfg.AllowedAPIOrigins, apiMux, cfg.AllowedAPIPreviewSites...)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", cfg.HTTPAddr, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok"))
	})
	if application.cellarStore != nil && application.component != "handpump" {
		mux.Handle("POST /log", &logendpoint.Endpoint{Cells: application, Logger: cfg.Logger})
	}
	mux.Handle("/api/", apiHandler)
	application.httpListener = listener
	application.httpServer = &http.Server{Handler: logHTTPRequests(cfg.Logger, mux), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}
	return nil
}

type projectionExpirySweep struct {
	name  string
	sweep func(context.Context, time.Time) error
}

func projectionExpirySweeps(meets *meetcache.Service, voting *votecache.Service, attendance *attendancecache.Service, currentMeets *currentmeetcache.Service, chat *chatcache.Service) []projectionExpirySweep {
	sweeps := make([]projectionExpirySweep, 0, 5)
	if voting != nil {
		sweeps = append(sweeps, projectionExpirySweep{name: "voting", sweep: voting.EvictExpired})
	}
	if attendance != nil {
		sweeps = append(sweeps, projectionExpirySweep{name: "attendance", sweep: attendance.EvictExpired})
	}
	if meets != nil {
		sweeps = append(sweeps, projectionExpirySweep{name: "individual Meet", sweep: meets.EvictExpired})
	}
	if currentMeets != nil {
		sweeps = append(sweeps, projectionExpirySweep{name: "current/open Meet", sweep: currentMeets.EvictExpired})
	}
	if chat != nil {
		sweeps = append(sweeps, projectionExpirySweep{name: "chat", sweep: chat.EvictExpired})
	}
	return sweeps
}

func sweepOnDemandProjections(ctx context.Context, now time.Time, logger *slog.Logger, sweeps []projectionExpirySweep) {
	for _, projection := range sweeps {
		if err := projection.sweep(ctx, now); err != nil {
			logger.Error("on-demand projection housekeeping failed", "projection", projection.name, "err", err)
		}
	}
}

func registerOnDemandProjectionHousekeeping(runtime *cellar.Cellar, clock cellar.Clock, logger *slog.Logger, sweeps []projectionExpirySweep) (*cellar.Timer, error) {
	if err := registerRetiredProjectionHousekeepingTimers(runtime); err != nil {
		return nil, err
	}
	if len(sweeps) == 0 {
		return nil, nil
	}
	timer, err := cellar.NewTimer("on-demand-projection.housekeeping", cellar.TimerConfig{
		Interval: time.Minute,
		Mode:     cellar.TimerFixedRate,
	}, func(ctx context.Context) error {
		sweepOnDemandProjections(ctx, clock.Now(), logger, sweeps)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := timer.Register(runtime); err != nil {
		return nil, err
	}
	if _, err := timer.Schedule(runtime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
		return nil, err
	}
	return timer, nil
}

func registerOrphanPushEndpointHousekeeping(runtime *cellar.Cellar, logger *slog.Logger, sweep func(context.Context) (int, error)) (*cellar.Timer, error) {
	if sweep == nil {
		return nil, fmt.Errorf("orphan push endpoint sweep is required")
	}
	timer, err := cellar.NewTimer("push-endpoint.orphan-housekeeping", cellar.TimerConfig{
		Interval: 7 * 24 * time.Hour,
		Mode:     cellar.TimerFixedRate,
	}, func(ctx context.Context) error {
		removed, err := sweep(ctx)
		if err != nil {
			logger.Error("orphan push endpoint housekeeping failed", "err", err)
			return nil
		}
		if removed > 0 {
			logger.Info("orphan push endpoints removed", "count", removed)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := timer.Register(runtime); err != nil {
		return nil, err
	}
	if _, err := timer.Schedule(runtime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
		return nil, err
	}
	return timer, nil
}

func registerRetiredProjectionHousekeepingTimers(runtime *cellar.Cellar) error {
	for _, name := range []cellar.HandlerName{
		"meet-projection.housekeeping",
		"voting-projection.housekeeping",
		"attendance-projection.housekeeping",
		"current-meet-projection.housekeeping",
		"chat-projection.housekeeping",
	} {
		timer, err := cellar.NewTimer(name, cellar.TimerConfig{Interval: time.Minute, Mode: cellar.TimerFixedRate}, func(context.Context) error {
			return nil
		})
		if err != nil {
			return err
		}
		if err := timer.Register(runtime); err != nil {
			return err
		}
		timer.StopProduction()
	}
	return nil
}

func registerCurrentMeetProjectionMidnightRetirement(runtime *cellar.Cellar, service *currentmeetcache.Service, logger *slog.Logger) (*cellar.Timer, error) {
	timer, err := cellar.NewCalendarTimer("current-meet-projection.midnight-retirement", cellar.TimerConfig{
		Mode:     cellar.TimerDailyCalendar,
		DailyAt:  "00:00",
		Location: "Europe/London",
	}, func(ctx context.Context, _ time.Time) error {
		if err := service.RetireBefore(ctx, service.CurrentDate()); err != nil {
			logger.Error("current-Meets midnight retirement failed", "err", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := timer.Register(runtime); err != nil {
		return nil, err
	}
	if _, err := timer.Schedule(runtime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
		return nil, err
	}
	return timer, nil
}

func dialFirestoreIPv4(ctx context.Context, address string) (net.Conn, error) {
	dialer := &net.Dialer{KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, "tcp4", address)
}

func (a *App) Run(ctx context.Context) error {
	if a.baseStore == nil {
		return fmt.Errorf("app is not initialised")
	}
	if a.component == "handpump" {
		return a.runHandPump(ctx)
	}
	if a.adminDeleteEvaluateOnce {
		return a.RunAdminDeleteEvaluation(ctx)
	}
	// Must precede Cellar so interrupted submissions are verified before any resend.
	if err := a.emailPlugin.RecoverSubmissions(ctx); err != nil {
		// Recovery is idempotent and reruns on the next start.
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("recover email submissions: %w", err)
	}

	producerCtx, producerCancel := context.WithCancel(ctx)
	executionCtx, executionCancel := context.WithCancel(context.WithoutCancel(ctx))
	runCancel := func() {
		producerCancel()
		executionCancel()
	}
	runDone := make(chan struct{})
	a.runMu.Lock()
	a.runCancel = runCancel
	a.runDone = runDone
	a.runMu.Unlock()
	var cellarDone chan struct{}
	drainRequested := false
	httpStopped := false
	defer func() {
		a.stopAcceptingWork()
		a.stopPeriodicTimerProduction()
		if !httpStopped {
			a.shutdownHTTP()
		}
		producerCancel()
		if !drainRequested {
			executionCancel()
		}
		a.closeListeners()
		executionCancel()
		if cellarDone != nil {
			_ = a.cellarRuntime.Stop()
			<-cellarDone
		}
		a.runMu.Lock()
		a.runCancel = nil
		a.runDone = nil
		a.runMu.Unlock()
		close(runDone)
	}()

	if a.diagnosticsConfiguration != nil {
		if err := a.diagnosticsConfiguration.Start(producerCtx); err != nil {
			return fmt.Errorf("start diagnostics configuration: %w", err)
		}
	}

	// Recipient and venue reads must see complete projections before any work runs.
	projections := []interface {
		Start(context.Context) error
		Ready() <-chan struct{}
	}{a.notificationProfileListener, a.venueCacheListener, a.groupCacheListener}
	if a.roleAuthorizationListener != nil {
		projections = append(projections, a.roleAuthorizationListener)
	}
	for _, projection := range projections {
		if err := projection.Start(producerCtx); err != nil {
			return fmt.Errorf("start projection listener: %w", err)
		}
	}
	readySignals := []<-chan struct{}{a.notificationProfileListener.Ready(), a.venueCacheListener.Ready(), a.groupCacheListener.Ready()}
	if a.roleAuthorizationListener != nil {
		readySignals = append(readySignals, a.roleAuthorizationListener.Ready())
	}
	var roleAuthorizationErrors <-chan error
	if a.roleAuthorizationListener != nil {
		roleAuthorizationErrors = a.roleAuthorizationListener.Errors()
	}
	for _, ready := range readySignals {
		select {
		case <-ready:
		case err := <-a.notificationProfileListener.Errors():
			return fmt.Errorf("notification profile projection failed: %w", err)
		case err := <-a.venueCacheListener.Errors():
			return fmt.Errorf("venue cache projection failed: %w", err)
		case err := <-a.groupCacheListener.Errors():
			return fmt.Errorf("group cache projection failed: %w", err)
		case err := <-roleAuthorizationErrors:
			return fmt.Errorf("role authorisation listener failed: %w", err)
		case <-producerCtx.Done():
			a.logger.Info("run context cancelled before projections were ready")
			return nil
		}
	}

	if a.autoCompleteReconciler != nil {
		if err := a.reconcilePersistedAutoCompleteSchedules(producerCtx); err != nil {
			return fmt.Errorf("load startup auto-completion schedules: %w", err)
		}
		for groupID := range a.autoCompleteReconciler.Schedules() {
			persisted, stateErr := a.cellarRuntime.LoadTimerState(autocompletelistener.TimerNameForGroup(groupID))
			if stateErr != nil || persisted.Config.Calendar == nil || persisted.NotBefore == nil || persisted.NotBefore.After(a.clock.Now()) {
				continue
			}
			schedule := persisted.Config.Calendar
			occurrence, err := cellar.LatestCalendarOccurrence(a.clock.Now(), cellar.TimerConfig{
				Mode:     cellar.TimerCalendar,
				Calendar: schedule,
			})
			if err != nil {
				return fmt.Errorf("calculate startup auto-completion occurrence: %w", err)
			}
			if err := a.autoCompleteListener.RunOnce(producerCtx, string(autocompletelistener.TimerNameForGroup(groupID)), groupID, occurrence, schedule.Timezone); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return nil
				}
				return fmt.Errorf("enqueue startup auto-completion discovery: %w", err)
			}
			if err := a.autoCompleteReconciler.AdvanceTimer(producerCtx, groupID, schedule); err != nil {
				return fmt.Errorf("advance startup auto-completion timer: %w", err)
			}
		}
	}

	cellarErr := make(chan error, 1)
	cellarDone = make(chan struct{})
	go func() {
		defer close(cellarDone)
		cellarErr <- a.cellarRuntime.Start(executionCtx)
	}()
	select {
	case <-a.cellarRuntime.Ready():
	case err := <-cellarErr:
		return fmt.Errorf("start cellar: %w", err)
	}

	if a.autoCompleteReconciler != nil && a.groupCacheService != nil {
		if err := a.autoCompleteReconciler.Start(producerCtx, a.groupCacheService); err != nil {
			return fmt.Errorf("start auto-completion schedule reconciler: %w", err)
		}
	}

	if a.eventVenueListener != nil {
		if err := a.eventVenueListener.Start(producerCtx); err != nil {
			return fmt.Errorf("start event venue listener: %w", err)
		}
	}

	if a.newPollListener != nil {
		if err := a.newPollListener.Start(producerCtx); err != nil {
			return fmt.Errorf("start new poll listener: %w", err)
		}
	}

	if a.completedPollListener != nil {
		if err := a.completedPollListener.Start(producerCtx); err != nil {
			return fmt.Errorf("start completed poll listener: %w", err)
		}
	}
	if a.adminDeleteListener != nil {
		if err := a.adminDeleteListener.Start(producerCtx); err != nil {
			return fmt.Errorf("start admin-delete listener: %w", err)
		}
	}

	if err := a.chatMessageListener.Start(producerCtx); err != nil {
		return fmt.Errorf("start chat message listener: %w", err)
	}
	if err := a.pushTestListener.Start(producerCtx); err != nil {
		return fmt.Errorf("start push test listener: %w", err)
	}
	if err := a.testEmailListener.Start(producerCtx); err != nil {
		return fmt.Errorf("start test email listener: %w", err)
	}
	if err := a.notificationMirrorListener.Start(producerCtx); err != nil {
		return fmt.Errorf("start notification mirror listener: %w", err)
	}

	if a.httpServer != nil {
		go func() {
			if err := a.httpServer.Serve(a.httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				a.logger.Error("http server stopped unexpectedly", "err", err)
			}
		}()
	}
	if a.internalHTTPServer != nil {
		go func() {
			if err := a.internalHTTPServer.Serve(a.internalHTTPListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				a.logger.Error("Landlord internal HTTP server stopped unexpectedly", "err", err)
			}
		}()
	}

	select {
	case <-ctx.Done():
		a.logger.Info("run context cancelled, shutting down")
		var drainCtx context.Context
		if a.shutdownDrainTimeout > 0 {
			drainRequested = true
			var cancelDrain context.CancelFunc
			drainCtx, cancelDrain = context.WithTimeout(context.Background(), a.shutdownDrainTimeout)
			defer cancelDrain()
		}
		a.stopAcceptingWork()
		a.stopPeriodicTimerProduction()
		if a.shutdownDrainTimeout > 0 {
			a.claimGate.Close()
			if err := a.cellarRuntime.BeginDrain(); err != nil {
				executionCancel()
				a.logDrainOutcome("execution-failure", err)
				return fmt.Errorf("begin Cellar drain: %w", err)
			}
			a.logger.Info("Landlord shutdown drain started", "timeout", a.shutdownDrainTimeout)
			a.shutdownHTTPWithContext(drainCtx)
			httpStopped = true
			producerCancel()
			if err := a.closeListeners(); err != nil {
				executionCancel()
				_ = a.cellarRuntime.Stop()
				<-cellarDone
				a.logDrainOutcome("execution-failure", err)
				return fmt.Errorf("stop Landlord producers: %w", err)
			}
			err := a.cellarRuntime.WaitForDrain(drainCtx)
			switch {
			case errors.Is(drainCtx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
				a.logDrainOutcome("deadline", err)
			case err == nil:
				a.logDrainOutcome("quiescence", nil)
			case err != nil:
				a.logDrainOutcome("execution-failure", err)
				return fmt.Errorf("run cellar: %w", err)
			}
		}
		return nil
	case err := <-a.notificationProfileListener.Errors():
		return fmt.Errorf("notification profile projection failed: %w", err)
	case err := <-a.venueCacheListener.Errors():
		return fmt.Errorf("venue cache projection failed: %w", err)
	case err := <-a.groupCacheListener.Errors():
		return fmt.Errorf("group cache projection failed: %w", err)
	case err := <-cellarErr:
		if errors.Is(err, context.Canceled) && errors.Is(executionCtx.Err(), context.Canceled) {
			return nil
		}
		// The scheduler stopping ends the whole application, so say so on the way out
		// rather than only via the process exit code.
		if err != nil {
			a.logger.Error("cellar scheduler stopped, shutting down", "err", err)
			return fmt.Errorf("run cellar: %w", err)
		}
		a.logger.Warn("cellar scheduler stopped without error, shutting down")
	}
	return nil
}

func (a *App) stopPeriodicTimerProduction() {
	for _, timer := range a.periodicTimers {
		timer.StopProduction()
	}
}

func (a *App) logDrainOutcome(outcome string, err error) {
	active, listErr := a.cellarStore.ListActive()
	if listErr != nil {
		a.logger.Warn("Landlord shutdown drain finished", "outcome", outcome, "err", err, "list_error", listErr)
		return
	}
	remaining := summarizeDrainWork(active, time.Now())
	a.logger.Info(
		"Landlord shutdown drain finished",
		"outcome", outcome,
		"remaining_cells", len(active),
		"remaining_runnable", remaining.runnable,
		"remaining_in_flight", remaining.inFlight,
		"remaining_deferred", remaining.deferred,
		"remaining_other_blocked", remaining.otherBlocked,
		"err", err,
	)
}

type drainWorkSummary struct {
	runnable     int
	inFlight     int
	deferred     int
	otherBlocked int
}

func summarizeDrainWork(cells []cellar.Cell, now time.Time) drainWorkSummary {
	var summary drainWorkSummary
	for _, cell := range cells {
		switch {
		case cell.State == cellar.CellStateClaimed:
			summary.inFlight++
		case cell.NotBefore != nil && cell.NotBefore.After(now):
			summary.deferred++
		case cell.State == cellar.CellStateReady:
			summary.runnable++
		default:
			summary.otherBlocked++
		}
	}
	return summary
}

func (a *App) runHandPump(ctx context.Context) error {
	defer a.shutdownHTTP()
	runCtx, cancel := context.WithCancel(ctx)
	runDone := make(chan struct{})
	a.runMu.Lock()
	a.runCancel = cancel
	a.runDone = runDone
	a.runMu.Unlock()
	defer func() {
		for _, timer := range a.periodicTimers {
			timer.StopProduction()
		}
		cancel()
		a.runMu.Lock()
		a.runCancel = nil
		a.runDone = nil
		a.runMu.Unlock()
		close(runDone)
	}()
	projections := []interface {
		Start(context.Context) error
		Ready() <-chan struct{}
	}{a.notificationProfileListener, a.venueCacheListener, a.groupCacheListener}
	if a.roleAuthorizationListener != nil {
		projections = append(projections, a.roleAuthorizationListener)
	}
	for _, projection := range projections {
		if err := projection.Start(runCtx); err != nil {
			return fmt.Errorf("start HandPump projection: %w", err)
		}
	}
	readySignals := []<-chan struct{}{a.notificationProfileListener.Ready(), a.venueCacheListener.Ready(), a.groupCacheListener.Ready()}
	if a.roleAuthorizationListener != nil {
		readySignals = append(readySignals, a.roleAuthorizationListener.Ready())
	}
	var roleAuthorizationErrors <-chan error
	if a.roleAuthorizationListener != nil {
		roleAuthorizationErrors = a.roleAuthorizationListener.Errors()
	}
	for _, ready := range readySignals {
		select {
		case <-ready:
		case err := <-a.notificationProfileListener.Errors():
			return fmt.Errorf("notification profile projection failed: %w", err)
		case err := <-a.venueCacheListener.Errors():
			return fmt.Errorf("venue cache projection failed: %w", err)
		case err := <-a.groupCacheListener.Errors():
			return fmt.Errorf("group cache projection failed: %w", err)
		case err := <-roleAuthorizationErrors:
			return fmt.Errorf("role authorisation listener failed: %w", err)
		case <-runCtx.Done():
			return nil
		}
	}
	if a.httpServer == nil {
		return fmt.Errorf("HandPump requires its public HTTP listener")
	}
	go func() {
		if err := a.httpServer.Serve(a.httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.logger.Error("HandPump HTTP server stopped unexpectedly", "err", err)
		}
	}()
	cellarDone := make(chan error, 1)
	go func() { cellarDone <- a.cellarRuntime.Start(runCtx) }()
	cellarResultConsumed := false
	defer func() {
		cancel()
		_ = a.cellarRuntime.Stop()
		if !cellarResultConsumed {
			<-cellarDone
		}
	}()
	select {
	case <-ctx.Done():
		return nil
	case err := <-cellarDone:
		cellarResultConsumed = true
		if err != nil {
			return fmt.Errorf("HandPump Cellar stopped: %w", err)
		}
		if ctx.Err() == nil {
			return fmt.Errorf("HandPump Cellar stopped unexpectedly")
		}
		return nil
	case err := <-a.notificationProfileListener.Errors():
		return fmt.Errorf("notification profile projection failed: %w", err)
	case err := <-a.venueCacheListener.Errors():
		return fmt.Errorf("venue cache projection failed: %w", err)
	case err := <-a.groupCacheListener.Errors():
		return fmt.Errorf("group cache projection failed: %w", err)
	}
}

func (a *App) RunAdminDeleteEvaluation(ctx context.Context) error {
	if a.baseStore == nil {
		return fmt.Errorf("app is not initialised")
	}
	if err := a.awaitGroupProjection(ctx); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	if a.adminDeleteListener == nil {
		return fmt.Errorf("admin-delete listener is not configured")
	}
	requestIDs, err := a.adminDeleteListener.RunOnce(ctx)
	if err != nil {
		return fmt.Errorf("evaluate pending admin-delete requests: %w", err)
	}
	if len(requestIDs) == 0 {
		return nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	runDone := make(chan struct{})
	runErr := make(chan error, 1)
	a.runMu.Lock()
	a.runCancel = cancel
	a.runDone = runDone
	a.runMu.Unlock()
	go func() {
		defer close(runDone)
		err := a.cellarRuntime.Start(runCtx)
		runErr <- err
		cancel()
	}()
	var waitErr error
	if a.adminDeleteDryRun {
		waitErr = a.waitForAdminDeleteDryRun(runCtx, requestIDs)
	} else {
		waitErr = a.adminDeleteListener.WaitForTerminal(runCtx, requestIDs)
	}
	cancel()
	<-runDone
	cellarErr := <-runErr
	a.runMu.Lock()
	a.runCancel = nil
	a.runDone = nil
	a.runMu.Unlock()
	if cellarErr != nil {
		return fmt.Errorf("run Cellar for admin-delete evaluation: %w", cellarErr)
	}
	if waitErr != nil {
		return fmt.Errorf("wait for admin-delete request outcomes: %w", waitErr)
	}
	return nil
}

func (a *App) waitForAdminDeleteDryRun(ctx context.Context, requestIDs []string) error {
	requests := make(map[string]bool, len(requestIDs))
	for _, requestID := range requestIDs {
		requests[requestID] = true
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		cells, err := a.cellarStore.ListActive()
		if err != nil {
			return err
		}
		pending := false
		for _, cell := range cells {
			for _, step := range cell.Steps {
				if step.HandlerName != truths.AdminDeletePreviewFanout && step.HandlerName != admindeletesvc.HandlerPreviewRequest {
					continue
				}
				var request truths.AdminDeleteRequested
				if err := json.Unmarshal(step.Payload, &request); err != nil {
					return fmt.Errorf("decode active admin-delete request: %w", err)
				}
				if requests[request.Identity()] {
					pending = true
				}
			}
		}
		if !pending {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (a *App) awaitGroupProjection(ctx context.Context) error {
	a.groupCacheStartMu.Lock()
	var startErr error
	if !a.groupCacheStarted {
		startErr = a.groupCacheListener.Start(ctx)
		if startErr == nil {
			a.groupCacheStarted = true
		}
	}
	a.groupCacheStartMu.Unlock()
	if startErr != nil {
		return fmt.Errorf("start Group projection: %w", startErr)
	}
	select {
	case <-a.groupCacheListener.Ready():
		return nil
	case err := <-a.groupCacheListener.Errors():
		return fmt.Errorf("group cache projection failed: %w", err)
	case <-ctx.Done():
		return nil
	}
}

func (a *App) Close() error {
	a.stopAcceptingWork()
	a.shutdownHTTP()
	if a.meetCacheService != nil {
		a.meetCacheService.Close()
	}
	if a.votingCacheService != nil {
		a.votingCacheService.Close()
	}
	if a.attendanceCacheService != nil {
		a.attendanceCacheService.Close()
	}
	if a.currentMeetCacheService != nil {
		a.currentMeetCacheService.Close()
	}
	if a.chatCacheService != nil {
		a.chatCacheService.Close()
	}
	a.runMu.Lock()
	runCancel := a.runCancel
	runDone := a.runDone
	a.runMu.Unlock()
	if runCancel != nil {
		runCancel()
		_ = a.cellarRuntime.Stop()
		if runDone != nil {
			<-runDone
		}
	}
	if runCancel == nil || a.component == "handpump" {
		a.closeListeners()
	}
	if a.baseStore == nil {
		return nil
	}
	var closeErrs []error
	if a.firestoreClient != nil {
		closeErrs = append(closeErrs, a.firestoreClient.Close())
	}
	closeErrs = append(closeErrs, a.baseStore.Close())
	return errors.Join(closeErrs...)
}

func (a *App) reconcilePersistedAutoCompleteSchedules(ctx context.Context) error {
	if a.autoCompleteReconciler == nil {
		return nil
	}
	if a.firestoreClient != nil {
		documents, err := a.firestoreClient.Collection("groups").Documents(ctx).GetAll()
		if err != nil {
			return err
		}
		for _, document := range documents {
			if err := a.autoCompleteReconciler.ReconcileDocument(ctx, document.Ref.ID, document.Data(), document.UpdateTime); err != nil {
				return err
			}
		}
		return nil
	}
	if a.groupCacheService == nil {
		return nil
	}
	stream, err := a.groupCacheService.Watch(ctx)
	if err != nil {
		return err
	}
	defer stream.Stop()
	changes, err := stream.Next()
	if err != nil {
		return err
	}
	for _, change := range changes {
		if change.Kind == groupcache.ChangeRemoved {
			if err := a.autoCompleteReconciler.Reconcile(ctx, change.Doc.ID, nil, change.Doc.UpdateTime); err != nil {
				return err
			}
			continue
		}
		if err := a.autoCompleteReconciler.ReconcileDocument(ctx, change.Doc.ID, change.Doc.Data, change.Doc.UpdateTime); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) closeListeners() error {
	var closeErrs []error
	if a.autoCompleteReconciler != nil {
		closeErrs = append(closeErrs, a.autoCompleteReconciler.Close())
	}
	if a.venueStreamHub != nil {
		a.venueStreamHub.Shutdown()
	}
	if a.votingStreamHub != nil {
		a.votingStreamHub.Shutdown()
	}
	if a.chatStreamHub != nil {
		a.chatStreamHub.Shutdown()
	}
	if a.diagnosticsConfiguration != nil {
		closeErrs = append(closeErrs, a.diagnosticsConfiguration.Close())
	}
	if a.eventVenueListener != nil {
		closeErrs = append(closeErrs, a.eventVenueListener.Close())
	}
	if a.newPollListener != nil {
		closeErrs = append(closeErrs, a.newPollListener.Close())
	}
	if a.completedPollListener != nil {
		closeErrs = append(closeErrs, a.completedPollListener.Close())
	}
	if a.adminDeleteListener != nil {
		closeErrs = append(closeErrs, a.adminDeleteListener.Close())
	}
	if a.chatMessageListener != nil {
		closeErrs = append(closeErrs, a.chatMessageListener.Close())
	}
	if a.pushTestListener != nil {
		closeErrs = append(closeErrs, a.pushTestListener.Close())
	}
	if a.testEmailListener != nil {
		closeErrs = append(closeErrs, a.testEmailListener.Close())
	}
	if a.notificationMirrorListener != nil {
		closeErrs = append(closeErrs, a.notificationMirrorListener.Close())
	}
	if a.venueCacheListener != nil {
		closeErrs = append(closeErrs, a.venueCacheListener.Close())
	}
	if a.groupCacheListener != nil {
		closeErrs = append(closeErrs, a.groupCacheListener.Close())
	}
	if a.roleAuthorizationListener != nil {
		closeErrs = append(closeErrs, a.roleAuthorizationListener.Close())
	}
	if a.notificationProfileListener != nil {
		closeErrs = append(closeErrs, a.notificationProfileListener.Close())
	}
	return errors.Join(closeErrs...)
}

// shutdownHTTP stops accepting new HTTP requests before Cellar is drained and
// stopped, per docs/adr/0007-lifecycle.md. It is safe to call more than once and
// when HTTP is disabled.
func (a *App) shutdownHTTP() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.shutdownHTTPWithContext(ctx)
}

func (a *App) shutdownHTTPWithContext(ctx context.Context) {
	if a.httpServer != nil {
		_ = a.httpServer.Shutdown(ctx)
	}
	if a.internalHTTPServer != nil {
		_ = a.internalHTTPServer.Shutdown(ctx)
	}
	if a.httpListener != nil {
		_ = a.httpListener.Close()
	}
	if a.internalHTTPListener != nil {
		_ = a.internalHTTPListener.Close()
	}
}

// HTTPAddr returns the bound address of the HTTP server, or "" if HTTP is disabled.
func (a *App) HTTPAddr() string {
	if a.httpListener == nil {
		return ""
	}
	return a.httpListener.Addr().String()
}

// InternalHTTPAddr returns the bound private Landlord API address, or empty if disabled.
func (a *App) InternalHTTPAddr() string {
	if a.internalHTTPListener == nil {
		return ""
	}
	return a.internalHTTPListener.Addr().String()
}

func (a *App) AddCell(request cellar.CellRequest) error {
	a.workAdmissionMu.RLock()
	defer a.workAdmissionMu.RUnlock()
	if !a.acceptingWork {
		return ErrAppShuttingDown
	}
	_, err := a.cellarStore.Add([]cellar.CellRequest{request})
	return err
}

func (a *App) stopAcceptingWork() {
	a.workAdmissionMu.Lock()
	a.acceptingWork = false
	a.workAdmissionMu.Unlock()
}

var ErrAppShuttingDown = errors.New("application is shutting down")

// IdempotencyClaimed reports whether an identity has already been claimed.
func (a *App) IdempotencyClaimed(ctx context.Context, listener, eventKey string) (bool, error) {
	return a.idempotencyStore.Exists(ctx, listener, eventKey)
}

func (a *App) CellarStore() cellar.Store {
	return a.cellarStore
}

// NotifyScheduling asks Cellar to recheck work after application time advances.
func (a *App) NotifyScheduling() {
	a.cellarRuntime.NotifyScheduling()
}

// NotificationProfile returns the projection service, or nil when Firestore is disabled.
func (a *App) NotificationProfile() *notificationprofile.Service {
	return a.notificationProfileService
}

// sqliteDSN configures the shared database. _txlock=immediate takes the write lock at
// BEGIN: without it a deferred transaction that upgrades from read to write fails with
// SQLITE_BUSY_SNAPSHOT straight away, which busy_timeout does not retry.
func sqliteDSN(path string) string {
	return path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
}

// registerTruthFanouts registers every Truth's native Cellar Fanout with the
// runtime. It must run after every Plugin has declared its handlers via the
// truths package's per-Truth Registry.Register.
func registerTruthFanouts(cellarRuntime *cellar.Cellar) error {
	registrars := []func(*cellar.Cellar) error{
		registerFanout[truths.PollObservedPayload](truths.PollOpenedRegistry),
		registerFanout[truths.PollObservedPayload](truths.PollCompletedRegistry),
		registerFanout[truths.EventVenueObserved](truths.EventVenueObservedRegistry),
		registerFanout[truths.StaleEvent](truths.StaleEventRegistry),
		registerFanout[truths.CreateMeetForEventOccurrence](truths.CreateMeetForEventOccurrenceRegistry),
		registerFanout[truths.LogMessage](truths.LogMessageRegistry),
		registerFanout[truths.DailyPollAutoCompleteDue](truths.DailyPollAutoCompleteDueRegistry),
		registerFanout[truths.ScheduledPollAutoCompleteDiscovery](truths.ScheduledPollAutoCompleteDiscoveryRegistry),
		registerFanout[truths.PollAutoCompletionDue](truths.PollAutoCompletionDueRegistry),
		registerFanout[truths.PollManualCompletionRequired](truths.PollManualCompletionRequiredRegistry),
		registerFanout[truths.ChatMessagePosted](truths.ChatMessagePostedRegistry),
		registerFanout[truths.PushTestRequested](truths.PushTestRequestedRegistry),
		registerFanout[truths.TestEmailRequested](truths.TestEmailRequestedRegistry),
		registerFanout[truths.AdminDeleteRequested](truths.AdminDeleteRequestedRegistry),
		registerFanout[truths.AdminDeleteRequested](truths.AdminDeletePreviewRegistry),
	}
	for _, registrar := range registrars {
		if err := registrar(cellarRuntime); err != nil {
			return err
		}
	}
	return nil
}

type adminDeleteDryRunGate struct {
	dryRun bool
	clock  cellar.Clock
	next   cellar.Handler[firebaseidempotency.StepPayload]
}

func (gate adminDeleteDryRunGate) Handle(ctx context.Context, payload firebaseidempotency.StepPayload) cellar.Result {
	listener := string(admindeletelistener.ListenerAdminDelete)
	if gate.dryRun && (payload.Listener == listener || payload.Listener == listener+".real_delete") {
		notBefore := gate.clock.Now().Add(5 * time.Second)
		return cellar.Retry{NotBefore: &notBefore}
	}
	return gate.next.Handle(ctx, payload)
}

func registerFanout[T any](registry *truths.Registry[T]) func(*cellar.Cellar) error {
	return func(cellarRuntime *cellar.Cellar) error {
		fanout, err := registry.Fanout()
		if err != nil {
			return err
		}
		return fanout.Register(cellarRuntime)
	}
}

type cleanupStack []func() error

func newCleanupStack() cleanupStack {
	return make(cleanupStack, 0, 4)
}

func (s *cleanupStack) Add(cleanup func() error) {
	*s = append(*s, cleanup)
}

func (s *cleanupStack) Run() {
	for index := len(*s) - 1; index >= 0; index-- {
		_ = (*s)[index]()
	}
}
