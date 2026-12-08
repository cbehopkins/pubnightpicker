package deletionrequests

import (
	"context"
	"fmt"
	"time"

	"last_orders/internal/lastorders/components/globaladmin"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const requestCollection = "admin_delete_requests"

type FirestoreStore struct {
	client *firestore.Client
}

// NewFirestoreStore creates a request store backed by Firestore.
func NewFirestoreStore(client *firestore.Client) (*FirestoreStore, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreStore{client: client}, nil
}

func (s *FirestoreStore) CreateRequest(ctx context.Context, requesterUID, targetUID string) (Request, error) {
	requestRef := s.client.Collection(requestCollection).NewDoc()
	reason := "admin_user_delete"
	if requesterUID == targetUID {
		reason = "self_service_account_delete"
	}
	data := map[string]any{
		"schemaVersion":    1,
		"targetUid":        targetUID,
		"targetEmail":      nil,
		"requestedByUid":   requesterUID,
		"requestedByEmail": nil,
		"reason":           reason,
		"scrubbedAppData":  false,
		"status":           "pending",
		"createdAt":        firestore.ServerTimestamp,
		"updatedAt":        firestore.ServerTimestamp,
	}
	rolesRef := s.client.Collection("roles").Doc("admin")
	err := s.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		admins := map[string]any{}
		adminsDoc, err := transaction.Get(rolesRef)
		if status.Code(err) != codes.NotFound {
			if err != nil {
				return fmt.Errorf("read global administrator grants: %w", err)
			}
			admins = adminsDoc.Data()
		}
		if requesterUID != targetUID && !globaladmin.HasGrant(admins, requesterUID) {
			return ErrNotAuthorised
		}
		if err := globaladmin.EnsureCanRemove(admins, targetUID); err != nil {
			return ErrLastGlobalAdmin
		}
		return transaction.Create(requestRef, data)
	})
	if err != nil {
		return Request{}, err
	}
	return Request{ID: requestRef.ID, TargetUID: targetUID, RequestedByUID: requesterUID, Status: "pending"}, nil
}

func (s *FirestoreStore) GetRequest(ctx context.Context, requestID string) (Request, bool, error) {
	document, err := s.client.Collection(requestCollection).Doc(requestID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return Request{}, false, nil
	}
	if err != nil {
		return Request{}, false, fmt.Errorf("read deletion request %q: %w", requestID, err)
	}
	data := document.Data()
	request := Request{ID: document.Ref.ID}
	request.TargetUID, _ = data["targetUid"].(string)
	request.RequestedByUID, _ = data["requestedByUid"].(string)
	request.Status, _ = data["status"].(string)
	request.CreatedAt = timestamp(data["createdAt"])
	request.UpdatedAt = timestamp(data["updatedAt"])
	request.AuthDeletedAt = timestamp(data["authDeletedAt"])
	request.LastError, _ = data["lastError"].(string)
	if request.TargetUID == "" || request.RequestedByUID == "" || request.Status == "" {
		return Request{}, true, fmt.Errorf("deletion request %q is malformed", requestID)
	}
	return request, true, nil
}

func (s *FirestoreStore) IsGlobalAdmin(ctx context.Context, uid string) (bool, error) {
	document, err := s.client.Collection("roles").Doc("admin").Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return globaladmin.HasGrant(document.Data(), uid), nil
}

func timestamp(value any) time.Time {
	if value, ok := value.(time.Time); ok {
		return value
	}
	return time.Time{}
}
