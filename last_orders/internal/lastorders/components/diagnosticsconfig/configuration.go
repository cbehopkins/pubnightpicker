package diagnosticsconfig

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	firestoreiterator "google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const AdminDeleteDocumentPath = "config/admin_delete"

type Configuration struct {
	Settings          Settings
	AdminDeletePaused bool
}

type FirestoreStore struct {
	client *firestore.Client
}

func NewFirestoreStore(client *firestore.Client) (*FirestoreStore, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreStore{client: client}, nil
}

func (store *FirestoreStore) Read(ctx context.Context) (Configuration, error) {
	settingsSnapshot, err := store.client.Doc(DocumentPath).Get(ctx)
	if err != nil && status.Code(err) != codes.NotFound {
		return Configuration{}, fmt.Errorf("read diagnostics configuration: %w", err)
	}
	var settings Settings
	if err == nil {
		settings, err = Decode(settingsSnapshot.Data())
		if err != nil {
			return Configuration{}, err
		}
	}
	paused, err := store.ensureAdminDeleteConfig(ctx)
	if err != nil {
		return Configuration{}, err
	}
	return Configuration{Settings: settings, AdminDeletePaused: paused}, nil
}

func (store *FirestoreStore) Update(ctx context.Context, fields map[string]bool) error {
	diagnosticsFields := make(map[string]any)
	adminDeleteFields := make(map[string]any)
	for field, value := range fields {
		switch field {
		case "silence_notifications":
			diagnosticsFields[SilenceField] = value
		case "notify_poll_actor_when_silenced":
			diagnosticsFields["NotifyPollActorWhenSilenced"] = value
		case "keep_chat_notifications_when_silenced":
			diagnosticsFields["KeepChatNotificationsWhenSilenced"] = value
		case "admin_delete_paused":
			adminDeleteFields["paused"] = value
		default:
			return fmt.Errorf("unknown configuration field %q", field)
		}
	}
	if len(diagnosticsFields)+len(adminDeleteFields) == 0 {
		return fmt.Errorf("at least one configuration field is required")
	}
	return store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if len(diagnosticsFields) != 0 {
			if err := transaction.Set(store.client.Doc(DocumentPath), diagnosticsFields, firestore.MergeAll); err != nil {
				return err
			}
		}
		if len(adminDeleteFields) != 0 {
			if err := transaction.Set(store.client.Doc(AdminDeleteDocumentPath), adminDeleteFields, firestore.MergeAll); err != nil {
				return err
			}
		}
		return nil
	})
}

func (store *FirestoreStore) Watch(ctx context.Context, update func(Configuration)) error {
	configuration, err := store.Read(ctx)
	if err != nil {
		return err
	}
	update(configuration)

	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	updates := make(chan configurationUpdate, 2)
	go store.watchDiagnostics(watchCtx, updates)
	go store.watchAdminDelete(watchCtx, updates)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result := <-updates:
			if result.err != nil {
				return result.err
			}
			if result.settings != nil {
				configuration.Settings = *result.settings
			}
			if result.paused != nil {
				configuration.AdminDeletePaused = *result.paused
			}
			update(configuration)
		}
	}
}

type configurationUpdate struct {
	settings *Settings
	paused   *bool
	err      error
}

func (store *FirestoreStore) watchDiagnostics(ctx context.Context, updates chan<- configurationUpdate) {
	iterator := store.client.Doc(DocumentPath).Snapshots(ctx)
	defer iterator.Stop()
	for {
		snapshot, err := iterator.Next()
		if err != nil {
			if ctx.Err() == nil && err != firestoreiterator.Done {
				updates <- configurationUpdate{err: err}
			}
			return
		}
		settings, err := Decode(snapshot.Data())
		if err != nil {
			updates <- configurationUpdate{err: err}
			return
		}
		updates <- configurationUpdate{settings: &settings}
	}
}

func (store *FirestoreStore) watchAdminDelete(ctx context.Context, updates chan<- configurationUpdate) {
	iterator := store.client.Doc(AdminDeleteDocumentPath).Snapshots(ctx)
	defer iterator.Stop()
	for {
		snapshot, err := iterator.Next()
		if err != nil {
			if ctx.Err() == nil && err != firestoreiterator.Done {
				updates <- configurationUpdate{err: err}
			}
			return
		}
		paused := false
		if value, exists := snapshot.Data()["paused"]; exists {
			var ok bool
			paused, ok = value.(bool)
			if !ok {
				updates <- configurationUpdate{err: fmt.Errorf("%s.paused must be a boolean", AdminDeleteDocumentPath)}
				return
			}
		}
		updates <- configurationUpdate{paused: &paused}
	}
}

func (store *FirestoreStore) ensureAdminDeleteConfig(ctx context.Context) (bool, error) {
	var paused bool
	err := store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		snapshot, err := transaction.Get(store.client.Doc(AdminDeleteDocumentPath))
		if status.Code(err) == codes.NotFound {
			if err := transaction.Set(store.client.Doc(AdminDeleteDocumentPath), map[string]any{"paused": false}, firestore.MergeAll); err != nil {
				return err
			}
			paused = false
			return nil
		}
		if err != nil {
			return err
		}
		value, exists := snapshot.Data()["paused"]
		if !exists {
			if err := transaction.Set(store.client.Doc(AdminDeleteDocumentPath), map[string]any{"paused": false}, firestore.MergeAll); err != nil {
				return err
			}
			paused = false
			return nil
		}
		var ok bool
		paused, ok = value.(bool)
		if !ok {
			return fmt.Errorf("%s.paused must be a boolean", AdminDeleteDocumentPath)
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("initialise admin-delete configuration: %w", err)
	}
	return paused, nil
}
