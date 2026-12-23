package catalogueaudit

import (
	"context"
	"sort"

	"last_orders/internal/lastorders/components/firebaseauth"

	"cloud.google.com/go/firestore"
)

const Collection = "catalogue_action_audit"

func Record(ctx context.Context, client *firestore.Client, tx *firestore.Transaction, resourceType, resourceID, resourceName, action string, fields []string) error {
	principal, ok := firebaseauth.FromContext(ctx)
	if !ok {
		return nil
	}
	sortedFields := append([]string{}, fields...)
	sort.Strings(sortedFields)
	return tx.Create(client.Collection(Collection).NewDoc(), map[string]any{
		"at": firestore.ServerTimestamp, "actorUid": principal.UID, "actionType": action,
		"resourceType": resourceType, "resourceId": resourceID, "resourceName": resourceName,
		"changedFields": sortedFields,
	})
}
