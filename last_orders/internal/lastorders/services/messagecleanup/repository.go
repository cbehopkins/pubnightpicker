package messagecleanup

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	googleiterator "google.golang.org/api/iterator"
)

type firestoreRepository struct {
	client *firestore.Client
}

func (r *firestoreRepository) RemoveUser(ctx context.Context, targetUID string) (Result, error) {
	result := Result{}
	documents := r.client.Collection("messages").Where("uid", "==", targetUID).Documents(ctx)
	defer documents.Stop()

	for {
		document, err := documents.Next()
		if err == googleiterator.Done {
			return result, nil
		}
		if err != nil {
			return result, fmt.Errorf("list messages for anonymisation: %w", err)
		}

		updated, err := r.anonymiseDocument(ctx, document.Ref, targetUID)
		if err != nil {
			return result, fmt.Errorf("anonymise message %q: %w", document.Ref.ID, err)
		}
		if updated {
			result.UpdatedDocuments++
		}
	}
}

func (r *firestoreRepository) anonymiseDocument(ctx context.Context, ref *firestore.DocumentRef, targetUID string) (bool, error) {
	updated := false
	err := r.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		document, err := transaction.Get(ref)
		if err != nil {
			return err
		}
		uid, ok := document.Data()["uid"].(string)
		if !ok || uid != targetUID {
			return nil
		}
		updated = true
		return transaction.Update(ref, []firestore.Update{
			{Path: "uid", Value: "__deleted_user__"},
			{Path: "name", Value: "Deleted User"},
			{Path: "text", Value: "{user deleted}"},
			{Path: "deletedUserUid", Value: targetUID},
			{Path: "deletedAt", Value: firestore.ServerTimestamp},
		})
	})
	return updated, err
}
