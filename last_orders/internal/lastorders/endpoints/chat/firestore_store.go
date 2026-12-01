package chat

import (
	"context"
	"fmt"
	"sort"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"last_orders/internal/lastorders/components/chatcache"
)

type FirestoreStore struct {
	Client *firestore.Client
}

func NewFirestoreStore(client *firestore.Client) (*FirestoreStore, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreStore{Client: client}, nil
}

func (s *FirestoreStore) MeetExists(ctx context.Context, meetID string) (bool, error) {
	doc, err := s.Client.Collection("polls").Doc(meetID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return doc.Exists(), nil
}

func (s *FirestoreStore) Older(ctx context.Context, storedScopeType, scopeID string, beforeTime time.Time, beforeID string) ([]chatcache.Message, bool, error) {
	if beforeTime.IsZero() || beforeID == "" {
		return nil, false, fmt.Errorf("chat pagination boundary is required")
	}
	query := s.Client.Collection("messages").
		Where("scopeType", "==", storedScopeType).
		Where("scopeId", "==", scopeID).
		OrderBy("createdAt", firestore.Desc).
		OrderBy(firestore.DocumentID, firestore.Desc).
		StartAfter(beforeTime, beforeID).
		Limit(chatOlderPageLimit + 1)

	documents := query.Documents(ctx)
	defer documents.Stop()
	messages := make([]chatcache.Message, 0, chatOlderPageLimit)
	for len(messages) < chatOlderPageLimit+1 {
		document, err := documents.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, false, err
		}
		data := document.Data()
		createdAt, _ := data["createdAt"].(time.Time)
		name, _ := data["displayName"].(string)
		if name == "" {
			name, _ = data["name"].(string)
		}
		authorUID, _ := data["uid"].(string)
		text, _ := data["text"].(string)
		messages = append(messages, chatcache.Message{
			ID: document.Ref.ID, AuthorUserID: authorUID, Text: text, DisplayName: name, CreatedAt: createdAt,
		})
	}
	hasOlder := len(messages) > chatOlderPageLimit
	if len(messages) > chatOlderPageLimit {
		messages = messages[:chatOlderPageLimit]
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID < messages[j].ID
		}
		return messages[i].CreatedAt.Before(messages[j].CreatedAt)
	})
	return messages, hasOlder, nil
}

func (s *FirestoreStore) Inspect(ctx context.Context, storedScopeType, scopeID, messageID string) (string, error) {
	doc, err := s.Client.Collection("messages").Doc(messageID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return "", ErrMessageNotFound
	}
	if err != nil {
		return "", err
	}
	if !messageInScope(doc, storedScopeType, scopeID) {
		return "", ErrMessageNotFound
	}
	authorUID, _ := doc.Data()["uid"].(string)
	return authorUID, nil
}

func (s *FirestoreStore) Delete(ctx context.Context, storedScopeType, scopeID, messageID string) error {
	ref := s.Client.Collection("messages").Doc(messageID)
	err := s.Client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		doc, err := transaction.Get(ref)
		if status.Code(err) == codes.NotFound {
			return ErrMessageNotFound
		}
		if err != nil {
			return err
		}
		if !messageInScope(doc, storedScopeType, scopeID) {
			return ErrMessageNotFound
		}
		return transaction.Delete(ref)
	})
	return err
}

func messageInScope(doc *firestore.DocumentSnapshot, storedScopeType, scopeID string) bool {
	data := doc.Data()
	actualType, _ := data["scopeType"].(string)
	actualID, _ := data["scopeId"].(string)
	return actualType == storedScopeType && actualID == scopeID
}
