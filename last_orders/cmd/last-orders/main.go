package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/app"
	emailplugin "last_orders/internal/lastorders/plugins/email"
	pushplugin "last_orders/internal/lastorders/plugins/push"
)

type clockControlSetup interface {
	Clock() cellar.Clock
	Start(*app.App, *slog.Logger) error
	Close() error
	Addr() string
}

type clockControlSafety struct {
	AllowAuthEmulator    bool
	PushClient           string
	EnableRealAuthDelete bool
}

func main() {
	dbPathDefault := os.Getenv("LAST_ORDERS_DB_PATH")
	if dbPathDefault == "" {
		dbPathDefault = "./last-orders.db"
	}
	component := "all"
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "all", "landlord", "handpump":
			component = os.Args[1]
			os.Args = append(os.Args[:1], os.Args[2:]...)
		}
	}
	var (
		dbPath               = flag.String("db-path", dbPathDefault, "path to SQLite database")
		resetDB              = flag.Bool("reset-db", false, "delete the local SQLite database and sidecars before startup (destructive; requires exclusive access)")
		runFor               = flag.Duration("run-for", 0, "how long to run before graceful stop (0 means until signal)")
		pollDelay            = flag.Duration("cellar-poll-delay", 60*time.Millisecond, "delay between claim attempts")
		shutdownDrainTimeout = flag.Duration("shutdown-drain-timeout", 0, "Landlord shutdown drain allowance (0 disables draining; negative values are invalid)")
		reevaluateEvery      = flag.Duration("event-reevaluate-every", 24*time.Hour, "initial schedule interval for the durable event-venue re-evaluation timer (has no effect once the timer already exists; see docs/adr/0014)")
		httpAddr             = flag.String("http-addr", ":8080", "address to serve HTTP endpoints on (empty disables HTTP)")
		internalHTTPAddr     = flag.String("internal-http-addr", "", "private Landlord API listen address (Landlord mode; combined mode uses loopback automatically)")
		landlordURL          = flag.String("landlord-url", os.Getenv("LANDLORD_INTERNAL_URL"), "Landlord private API base URL (HandPump mode; defaults to LANDLORD_INTERNAL_URL)")
		allowAuthEmulator    = flag.Bool("allow-auth-emulator", false, "allow unsigned Firebase Auth tokens from a loopback emulator (development only)")
		pushClient           = flag.String("push-client", string(pushplugin.ClientDummy), "push delivery client: dummy or webpush")
		pollsSince           = flag.String("polls-since", "", "YYYY-MM-DD: initialize or advance the persisted poll/chat cutoff (empty uses stored state, then oldest poll or current app date)")
		adminDeleteOnce      = flag.Bool("admin-delete-evaluate-once", false, "evaluate pending admin-delete requests once, wait for their durable outcomes, then exit")
		enableRealAuthDelete = flag.Bool("enable-real-auth-delete", false, "explicitly permit real Firebase Auth deletion when admin delete is enabled and not in dry-run mode")
	)
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	clockControl, err := configureClockControl(os.LookupEnv, clockControlSafety{
		AllowAuthEmulator:    *allowAuthEmulator,
		PushClient:           *pushClient,
		EnableRealAuthDelete: *enableRealAuthDelete,
	})
	if err != nil {
		fatalf("configure E2E application clock: %v", err)
	}
	var applicationClock cellar.Clock
	if clockControl != nil {
		applicationClock = clockControl.Clock()
	}
	firestoreForceIPv4, err := boolFromEnv("LAST_ORDERS_FIRESTORE_FORCE_IPV4", true, os.LookupEnv)
	if err != nil {
		fatalf("configure Firestore transport: %v", err)
	}
	resetDBFromEnv, err := boolFromEnv("LAST_ORDERS_RESET_DB", false, os.LookupEnv)
	if err != nil {
		fatalf("configure database reset: %v", err)
	}
	adminDeleteEnabled, err := boolFromEnv("ENABLE_ADMIN_DELETE_REQUESTS", false, os.LookupEnv)
	if err != nil {
		fatalf("configure admin delete: %v", err)
	}
	adminDeleteDryRun, err := boolFromEnv("ADMIN_DELETE_DRY_RUN", true, os.LookupEnv)
	if err != nil {
		fatalf("configure admin delete: %v", err)
	}
	if *adminDeleteOnce && !adminDeleteEnabled {
		fatalf("-admin-delete-evaluate-once requires ENABLE_ADMIN_DELETE_REQUESTS=true")
	}
	if *enableRealAuthDelete {
		logger.Warn("real Firebase Auth deletion capability enabled")
	}
	effectiveHTTPAddr := *httpAddr
	if *adminDeleteOnce {
		effectiveHTTPAddr = ""
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *runFor > 0 {
		var timeoutCancel context.CancelFunc
		ctx, timeoutCancel = context.WithTimeout(ctx, *runFor)
		defer timeoutCancel()
	}

	emulatorHost := os.Getenv("FIRESTORE_EMULATOR_HOST")
	firebaseConfig, err := firebaseConfigFromEnv(ctx, os.LookupEnv)
	if err != nil {
		fatalf("configure Firebase: %v", err)
	}
	firestoreProjectID := firebaseConfig.firestoreProjectID
	if emulatorHost != "" {
		logger.Info("firestore emulator enabled", "firestore_emulator_host", emulatorHost, "project_id", firestoreProjectID)
	} else {
		logger.Info("firestore production enabled", "project_id", firestoreProjectID)
	}

	emailOptions, err := emailOptionsFromEnv(logger, os.Getenv)
	if err != nil {
		fatalf("configure email client: %v", err)
	}
	emailDailyLimit, err := dailyLimitFromEnv("LAST_ORDERS_EMAIL_DAILY_LIMIT", app.EmailDailyLimit, os.LookupEnv)
	if err != nil {
		fatalf("configure email rate limit: %v", err)
	}
	pushDailyLimit, err := dailyLimitFromEnv("LAST_ORDERS_PUSH_DAILY_LIMIT", app.PushDailyLimit, os.LookupEnv)
	if err != nil {
		fatalf("configure push rate limit: %v", err)
	}

	var allowedAPIOrigins []string
	if rawOrigins, configured := os.LookupEnv("LAST_ORDERS_ALLOWED_ORIGINS"); configured {
		allowedAPIOrigins = []string{}
		for _, origin := range strings.Split(rawOrigins, ",") {
			if origin = strings.TrimSpace(origin); origin != "" {
				allowedAPIOrigins = append(allowedAPIOrigins, origin)
			}
		}
	}
	var allowedAPIPreviewSites []string
	for _, site := range strings.Split(os.Getenv("LAST_ORDERS_ALLOWED_PREVIEW_SITES"), ",") {
		if site = strings.TrimSpace(site); site != "" {
			allowedAPIPreviewSites = append(allowedAPIPreviewSites, site)
		}
	}
	if *allowAuthEmulator && os.Getenv("FIREBASE_AUTH_EMULATOR_HOST") != "" {
		logger.Warn("Firebase Auth emulator enabled: unsigned tokens accepted for local development only")
	}
	if *resetDB || resetDBFromEnv {
		logger.Warn("resetting local SQLite database; pending durable work and local idempotency state will be lost", "db_path", *dbPath)
		if err := resetDatabaseFiles(*dbPath); err != nil {
			fatalf("reset database: %v", err)
		}
		logger.Info("local SQLite database reset complete", "db_path", *dbPath)
	}
	application, err := app.NewWithContext(ctx, app.Config{
		Component:               component,
		DBPath:                  *dbPath,
		PollDelay:               *pollDelay,
		ShutdownDrainTimeout:    *shutdownDrainTimeout,
		Logger:                  logger,
		Clock:                   applicationClock,
		EnableFirestore:         true,
		PollsSince:              *pollsSince,
		FirestoreProjectID:      firestoreProjectID,
		FirestoreForceIPv4:      firestoreForceIPv4,
		FirebaseCredentials:     firebaseConfig.credentials,
		EventReevaluateEvery:    *reevaluateEvery,
		AdminDeleteEnabled:      adminDeleteEnabled,
		AdminDeleteDryRun:       adminDeleteDryRun,
		EnableRealAuthDelete:    *enableRealAuthDelete,
		AdminDeleteEvaluateOnce: *adminDeleteOnce,
		HTTPAddr:                effectiveHTTPAddr,
		InternalHTTPAddr:        *internalHTTPAddr,
		LandlordInternalURL:     *landlordURL,
		InternalAPIToken:        os.Getenv("LANDLORD_INTERNAL_TOKEN"),
		AuthProjectID:           firebaseConfig.authProjectID,
		AllowAuthEmulator:       *allowAuthEmulator,
		AllowedAPIOrigins:       allowedAPIOrigins,
		AllowedAPIPreviewSites:  allowedAPIPreviewSites,
		Email:                   emailOptions,
		EmailDailyLimit:         emailDailyLimit,
		PushDailyLimit:          pushDailyLimit,
		Push: pushplugin.Options{
			Client:          pushplugin.ClientKind(*pushClient),
			VAPIDPrivateKey: os.Getenv("WEB_PUSH_VAPID_PRIVATE_KEY"),
			VAPIDSubject:    os.Getenv("WEB_PUSH_VAPID_SUBJECT"),
			BaseURL:         os.Getenv("PUBNIGHTPICKER_WEB_BASE_URL"),
		},
	})
	if err != nil {
		fatalf("initialise app: %v", err)
	}
	defer application.Close()
	if clockControl != nil {
		if err := clockControl.Start(application, logger); err != nil {
			fatalf("start E2E clock control: %v", err)
		}
		defer func() {
			if err := clockControl.Close(); err != nil {
				logger.Error("close E2E clock control", "err", err)
			}
		}()
		logger.Info("e2e application clock enabled", "initial_instant", applicationClock.Now().Format(time.RFC3339Nano), "control_addr", clockControl.Addr())
	}

	logger.Info("last-orders starting", "db_path", *dbPath)
	logger.Info("last-orders component selected", "component", component)
	logger.Info("push client selected", "client", *pushClient)
	if addr := application.HTTPAddr(); addr != "" {
		logger.Info("http endpoints listening", "addr", addr)
	}
	if addr := application.InternalHTTPAddr(); addr != "" {
		logger.Info("Landlord internal API listening", "addr", addr)
	}
	if err := application.Run(ctx); err != nil {
		fatalf("run app: %v", err)
	}

	logger.Info("last-orders stopped")
}

func resetDatabaseFiles(path string) error {
	if strings.TrimSpace(path) == "" || path == ":memory:" || strings.HasPrefix(path, "file:") || strings.ContainsAny(path, "?#") {
		return fmt.Errorf("database reset requires a plain filesystem path")
	}
	paths := []string{path + "-wal", path + "-shm", path + "-journal", path}
	for _, candidate := range paths {
		info, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect %q: %w", candidate, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to delete non-regular file %q", candidate)
		}
	}
	for _, candidate := range paths {
		if err := os.Remove(candidate); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("delete %q: %w", candidate, err)
		}
	}
	return nil
}

func emailOptionsFromEnv(logger *slog.Logger, getenv func(string) string) (emailplugin.Options, error) {
	options := emailplugin.Options{Client: emailplugin.ClientDummy, Logger: logger}
	mailtrapToken := strings.TrimSpace(getenv("MAILTRAP_TOKEN"))
	sweegoToken := strings.TrimSpace(getenv("SWEEGO_TOKEN"))
	if mailtrapToken != "" && sweegoToken != "" {
		return emailplugin.Options{}, fmt.Errorf("MAILTRAP_TOKEN and SWEEGO_TOKEN are mutually exclusive")
	}
	if mailtrapToken != "" {
		options.Client = emailplugin.ClientMailtrap
		options.MailtrapToken = mailtrapToken
		options.MailtrapSandboxToken = strings.TrimSpace(getenv("MAILTRAP_SANDBOX_TOKEN"))
		if raw := strings.TrimSpace(getenv("MAILTRAP_SANDBOX_ID")); raw != "" {
			inboxID, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || inboxID <= 0 {
				return emailplugin.Options{}, fmt.Errorf("MAILTRAP_SANDBOX_ID must be a positive integer")
			}
			options.MailtrapSandboxID = inboxID
		}
		logger.Info("Mailtrap email client enabled")
		return options, nil
	}
	sweegoProvider := strings.TrimSpace(getenv("SWEEGO_PROVIDER"))
	if sweegoToken != "" || sweegoProvider != "" {
		options.Client = emailplugin.ClientSweego
		options.SweegoToken = sweegoToken
		options.SweegoProvider = sweegoProvider
		options.SweegoBaseURL = getenv("SWEEGO_BASE_URL")
		logger.Info("Sweego email client enabled", "provider", sweegoProvider)
	} else {
		logger.Warn("dummy email client enabled; no Mailtrap or Sweego requests will be made")
	}
	return options, nil
}

func dailyLimitFromEnv(name string, fallback int, lookup func(string) (string, bool)) (int, error) {
	raw, configured := lookup(name)
	if !configured {
		return fallback, nil
	}
	maximum, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || maximum <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return maximum, nil
}

func boolFromEnv(name string, fallback bool, lookup func(string) (string, bool)) (bool, error) {
	raw, configured := lookup(name)
	if !configured {
		return fallback, nil
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", name)
	}
	return value, nil
}

func fatalf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
