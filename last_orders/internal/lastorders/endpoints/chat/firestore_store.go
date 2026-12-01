package chat

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
