package chat

import (
	"context"
	"fmt"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type FirestoreAuthorizer struct {
	client *firestore.Client
}

func NewFirestoreAuthorizer(client *firestore.Client) (*FirestoreAuthorizer, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreAuthorizer{client: client}, nil
}

func (a *FirestoreAuthorizer) CanPost(ctx context.Context, uid string) (bool, error) {
	for _, role := range []string{"admin", "canChat"} {
		document, err := a.client.Collection("roles").Doc(role).Get(ctx)
		if status.Code(err) == codes.NotFound {
			continue
		}
		if err != nil {
			return false, err
		}
		allowed, _ := document.Data()[uid].(bool)
		if allowed {
			return true, nil
		}
	}
	return false, nil
}

type FirestoreProfiles struct {
	client *firestore.Client
}

func NewFirestoreProfiles(client *firestore.Client) (*FirestoreProfiles, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreProfiles{client: client}, nil
}

func (p *FirestoreProfiles) PublicName(ctx context.Context, uid string) (string, bool, error) {
	document, err := p.client.Collection("user-public").Doc(uid).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	name, ok := document.Data()["name"].(string)
	if !ok || name == "" {
		return "", false, nil
	}
	return name, true, nil
}

type FirestoreMeets struct {
	client *firestore.Client
}

func NewFirestoreMeets(client *firestore.Client) (*FirestoreMeets, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreMeets{client: client}, nil
}

func (m *FirestoreMeets) Exists(ctx context.Context, meetID string) (bool, error) {
	document, err := m.client.Collection("polls").Doc(meetID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return document.Exists(), nil
}

type FirestoreWriter struct {
	client *firestore.Client
}

func NewFirestoreWriter(client *firestore.Client) (*FirestoreWriter, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreWriter{client: client}, nil
}

func (w *FirestoreWriter) Create(ctx context.Context, input CreateInput) (Message, error) {
	ref := w.client.Collection("messages").NewDoc()
	data := map[string]any{
		"text":        input.Text,
		"uid":         input.AuthorUserID,
		"displayName": input.DisplayName,
		"scopeType":   input.ScopeType,
		"scopeId":     input.ScopeID,
		"createdAt":   firestore.ServerTimestamp,
	}
	err := w.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		if err := deletionguard.Check(ctx, transaction, w.client, input.AuthorUserID, time.Now().UTC()); err != nil {
			return err
		}
		return transaction.Create(ref, data)
	})
	if err != nil {
		return Message{}, err
	}
	document, err := ref.Get(ctx)
	if err != nil {
		return Message{}, err
	}
	return Message{
		ID:           ref.ID,
		AuthorUserID: input.AuthorUserID,
		Text:         input.Text,
		DisplayName:  input.DisplayName,
		CreatedAt:    document.UpdateTime,
	}, nil
}
