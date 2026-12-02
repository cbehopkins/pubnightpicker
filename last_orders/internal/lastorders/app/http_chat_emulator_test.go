package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"

	"last_orders/internal/lastorders/app"
	"last_orders/internal/lastorders/components/chatcache"
	"last_orders/internal/lastorders/components/firebaseauth"
	"last_orders/internal/lastorders/components/firebaseidempotency/firebaseidempotencytest"
)

type emptyChatCacheSource struct{}

func (emptyChatCacheSource) Watch(ctx context.Context, _, _ string) (chatcache.Stream, error) {
	return &emptyChatCacheStream{ctx: ctx}, nil
}

type emptyChatCacheStream struct {
	ctx context.Context
}

func (s *emptyChatCacheStream) Next() ([]chatcache.Document, error) {
	if s.ctx.Err() == nil {
		select {
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		case <-time.After(time.Millisecond):
			return []chatcache.Document{}, nil
		}
	}
	return nil, s.ctx.Err()
}

func (*emptyChatCacheStream) Stop() {}

func TestChatHTTPNewestPageAgainstEmulators(t *testing.T) {
	if testing.Short() {
		t.Skip("Firestore and Auth emulator integration test")
	}
	firestoreHost := strings.TrimSpace(os.Getenv("FIRESTORE_EMULATOR_HOST"))
	authHost := strings.TrimSpace(os.Getenv("FIREBASE_AUTH_EMULATOR_HOST"))
	if firestoreHost == "" || authHost == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST and FIREBASE_AUTH_EMULATOR_HOST must be set")
	}
	projectID := "demo-chat-http"
	t.Setenv("FIRESTORE_EMULATOR_HOST", firestoreHost)
	t.Setenv("FIREBASE_AUTH_EMULATOR_HOST", authHost)
	t.Setenv("GOOGLE_CLOUD_PROJECT", projectID)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	t.Setenv("LAST_ORDERS_FIREBASE_CREDENTIALS_JSON", "")
	t.Setenv("FIREBASE_AUTH_PROJECT_ID", projectID)

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	idToken, callerUID := createVotingEmulatorAccount(t, authHost, projectID)
	verifier, err := firebaseauth.New(ctx, projectID, true)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := verifier.Verify(ctx, idToken)
	if err != nil {
		t.Fatalf("direct emulator token verification: %v", err)
	}
	if principal.UID != callerUID {
		t.Fatalf("direct emulator token UID=%q, want %q", principal.UID, callerUID)
	}
	if _, err := client.Collection("roles").Doc("canChat").Set(ctx, map[string]any{callerUID: true}); err != nil {
		t.Fatal(err)
	}

	config := testConfig(t, t.TempDir()+"/chat-emulator.db", firebaseidempotencytest.NewInMemoryRemoteStandIn(true))
	config.EnableFirestore = true
	config.FirestoreProjectID = projectID
	config.AuthProjectID = projectID
	config.AuthVerifier = nil
	config.AllowAuthEmulator = true
	config.HTTPAddr = "127.0.0.1:0"
	config.ChatCacheSource = emptyChatCacheSource{}

	application, err := app.New(config)
	if err != nil {
		t.Fatalf("new app with chat emulator source: %v", err)
	}
	t.Cleanup(func() { _ = application.Close() })

	runCtx, stop := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() { runDone <- application.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("stop app: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("app did not stop")
		}
	})

	baseURL := "http://" + application.HTTPAddr()
	httpClient := &http.Client{Timeout: 8 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		response := doVenueRequest(t, httpClient, http.MethodGet, baseURL+"/api/chat/global/main/messages", "Bearer "+idToken, "")
		if response.StatusCode == http.StatusOK {
			var page struct {
				ScopeType string `json:"scope_type"`
				ScopeID   string `json:"scope_id"`
				Messages  []any  `json:"messages"`
			}
			if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
				response.Body.Close()
				t.Fatal(err)
			}
			response.Body.Close()
			if page.ScopeType != "global" || page.ScopeID != "main" || len(page.Messages) != 0 {
				t.Fatalf("chat page=%+v, want empty global/main page", page)
			}
			return
		}
		body := readVenueResponseBody(t, response)
		response.Body.Close()
		if time.Now().After(deadline) {
			t.Fatalf("chat newest page status=%d body=%s, want HTTP 200", response.StatusCode, body)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
