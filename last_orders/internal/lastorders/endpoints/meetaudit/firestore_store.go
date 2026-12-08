package meetaudit

import (
	"context"
	"errors"
	"time"

	"cloud.google.com/go/firestore"
)

const collectionName = "poll_action_audit"

type FirestoreStore struct {
	Client *firestore.Client
}

func (store FirestoreStore) Watch(ctx context.Context, filter Filter, update func([]Entry)) error {
	if store.Client == nil {
		return errors.New("meet audit Firestore client is unavailable")
	}
	query := store.Client.Collection(collectionName).OrderBy("at", firestore.Desc)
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
			entry, ok := auditEntry(document)
			if ok {
				entries = append(entries, entry)
			}
		}
		update(entries)
	}
}

func auditEntry(document *firestore.DocumentSnapshot) (Entry, bool) {
	data := document.Data()
	at, ok := data["at"].(time.Time)
	if !ok {
		return Entry{}, false
	}
	actionType, _ := data["actionType"].(string)
	meetID, _ := data["pollId"].(string)
	actorUID, _ := data["actorUid"].(string)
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
