package meetaudit

import (
	"context"
	"errors"
	"time"

	"last_orders/internal/lastorders/components/catalogueaudit"

	"cloud.google.com/go/firestore"
)

const collectionName = "poll_action_audit"

type FirestoreStore struct {
	Client    *firestore.Client
	Catalogue bool
}

func (store FirestoreStore) Watch(ctx context.Context, filter Filter, update func([]Entry)) error {
	if store.Client == nil {
		return errors.New("meet audit Firestore client is unavailable")
	}
	collection := collectionName
	if store.Catalogue {
		collection = catalogueaudit.Collection
	}
	query := store.Client.Collection(collection).OrderBy("at", firestore.Desc)
	if filter.Since != nil {
		query = query.Where("at", ">=", *filter.Since)
	}
	query = query.Limit(filter.Limit)
	snapshots := query.Snapshots(ctx)
	defer snapshots.Stop()
	for {
		snapshot, err := snapshots.Next()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		documents, err := snapshot.Documents.GetAll()
		if err != nil {
			return err
		}
		entries := make([]Entry, 0, len(documents))
		for _, document := range documents {
			entry, ok := auditEntry(document, store.Catalogue)
			if ok {
				entries = append(entries, entry)
			}
		}
		update(entries)
	}
}

func auditEntry(document *firestore.DocumentSnapshot, catalogue bool) (Entry, bool) {
	data := document.Data()
	at, ok := data["at"].(time.Time)
	if !ok {
		return Entry{}, false
	}
	actionType, _ := data["actionType"].(string)
	actorUID, _ := data["actorUid"].(string)
	if catalogue {
		resourceType, _ := data["resourceType"].(string)
		resourceID, _ := data["resourceId"].(string)
		resourceName, _ := data["resourceName"].(string)
		if actionType == "" || actorUID == "" || resourceID == "" || (resourceType != "venue" && resourceType != "location") {
			return Entry{}, false
		}
		entry := Entry{ID: document.Ref.ID, At: at.UTC(), ActionType: actionType, ActorUID: actorUID,
			ResourceType: resourceType, ResourceID: resourceID, ResourceName: resourceName}
		if fields, ok := data["changedFields"].([]any); ok {
			for _, field := range fields {
				if name, ok := field.(string); ok {
					entry.ChangedFields = append(entry.ChangedFields, name)
				}
			}
		}
		return entry, true
	}
	meetID, _ := data["pollId"].(string)
	meetDate, _ := data["pollDate"].(string)
	if actionType == "" || meetID == "" || actorUID == "" || meetDate == "" {
		return Entry{}, false
	}
	entry := Entry{
		ID:         document.Ref.ID,
		At:         at.UTC(),
		ActionType: actionType,
		MeetID:     meetID,
		ActorUID:   actorUID,
		MeetDate:   meetDate,
	}
	entry.SelectedVenueID, _ = data["selectedVenueId"].(string)
	entry.VenueName, _ = data["venueName"].(string)
	entry.RestaurantID, _ = data["restaurantId"].(string)
	entry.RestaurantTime, _ = data["restaurantTime"].(string)
	return entry, true
}
