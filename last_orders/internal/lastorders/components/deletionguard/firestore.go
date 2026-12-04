package deletionguard

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cloud.google.com/go/firestore"
)

// ErrDeletionInProgress identifies a user-data write blocked by an admitted deletion request.
var ErrDeletionInProgress = errors.New("account deletion is in progress")

// Check rejects a transaction while an unexpired deletion request exists for uid.
func Check(ctx context.Context, transaction *firestore.Transaction, client *firestore.Client, uid string, now time.Time) error {
	if uid == "" {
		return fmt.Errorf("user ID is required for deletion guard")
	}
	query := client.Collection("admin_delete_requests").Where("targetUid", "==", uid)
	documents, err := transaction.Documents(query).GetAll()
	if err != nil {
		return fmt.Errorf("read account deletion requests for %q: %w", uid, err)
	}
	for _, document := range documents {
		guardExpiresAt, ok := document.Data()["guardExpiresAt"].(time.Time)
		if ok && !guardExpiresAt.After(now) {
			continue
		}
		return ErrDeletionInProgress
	}
	return nil
}
