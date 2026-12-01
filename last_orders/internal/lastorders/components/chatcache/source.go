package chatcache

import (
	"context"
	"fmt"
	"sort"
	"time"

	"cloud.google.com/go/firestore"
)

type firestoreSource struct{ client *firestore.Client }

func NewFirestoreSource(client *firestore.Client) (Source, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &firestoreSource{client: client}, nil
}

func (s *firestoreSource) Watch(ctx context.Context, scopeType, scopeID string) (Stream, error) {
	if scopeType == "" || scopeID == "" {
		return nil, fmt.Errorf("chat scope is required")
	}
	query := s.client.Collection("messages").Where("scopeType", "==", scopeType).Where("scopeId", "==", scopeID).OrderBy("createdAt", firestore.Desc).OrderBy(firestore.DocumentID, firestore.Desc).Limit(NewestLimit)
	return &firestoreStream{iterator: query.Snapshots(ctx)}, nil
}

type firestoreStream struct {
	iterator *firestore.QuerySnapshotIterator
}

func (s *firestoreStream) Next() ([]Document, error) {
	snapshot, err := s.iterator.Next()
	if err != nil {
		return nil, err
	}
	matched, err := snapshot.Documents.GetAll()
	if err != nil {
		return nil, err
	}
	documents := make([]Document, 0, len(matched))
	for _, doc := range matched {
		data := doc.Data()
		var created time.Time
		if value, ok := data["createdAt"].(time.Time); ok {
			created = value
		}
		documents = append(documents, Document{ID: doc.Ref.ID, Exists: doc.Exists(), Data: data, Version: created})
	}
	sort.Slice(documents, func(i, j int) bool {
		left, right := documents[i].Version, documents[j].Version
		if left.Equal(right) {
			return documents[i].ID < documents[j].ID
		}
		return left.Before(right)
	})
	return documents, nil
}

func (s *firestoreStream) Stop() { s.iterator.Stop() }
