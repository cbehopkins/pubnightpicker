package venuecache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/catalogueaudit"

	"cloud.google.com/go/firestore"
	"golang.org/x/text/cases"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ChangeKind int

const (
	ChangeAdded ChangeKind = iota
	ChangeModified
	ChangeRemoved
)

type Document struct {
	ID         string
	Data       map[string]any
	UpdateTime time.Time
}

type Change struct {
	Kind ChangeKind
	Doc  Document
}

type ChangeStream interface {
	Next() ([]Change, error)
	Stop()
}

type Source interface {
	Get(context.Context, string) (Document, error)
	ListEventVenues(context.Context) ([]Document, error)
	Watch(context.Context) (ChangeStream, error)
}

type Writer interface {
	Create(context.Context, map[string]any) (Document, error)
	Patch(context.Context, string, map[string]any) (Document, error)
	CanManage(context.Context, string) (bool, error)
}

type ConditionalWriter interface {
	PatchWithBaseline(context.Context, string, []FieldUpdate, func(VenueProjection, []FieldUpdate) ([]FieldUpdate, []string, error)) (Document, []string, error)
}

type ConditionalDeleteWriter interface {
	SoftDeleteIfUnchanged(context.Context, string, time.Time) (Document, error)
}

type FirestoreSource struct {
	client *firestore.Client
}

var (
	ErrInvalidVenueName         = fmt.Errorf("venue name must be non-empty")
	ErrReservedVenueName        = fmt.Errorf("venue name is reserved")
	ErrDuplicateVenueName       = fmt.Errorf("venue name is already in use at this Location")
	ErrInvalidLocationReference = fmt.Errorf("venue location reference is invalid")
)

const (
	locationsCollection     = "locations"
	venueNameKeysCollection = "venue_name_keys"
)

func normalizeVenueName(name string) string {
	return cases.Fold().String(strings.TrimSpace(name))
}

func venueNameKey(locationID, normalizedName string) string {
	digest := sha256.Sum256([]byte(locationID + "\x00" + normalizedName))
	return hex.EncodeToString(digest[:])
}

func NewFirestoreSource(client *firestore.Client) (*FirestoreSource, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreSource{client: client}, nil
}

func (s *FirestoreSource) validateVenueWrite(ctx context.Context, tx *firestore.Transaction, venueID string, data map[string]any, current map[string]any) (map[string]any, error) {
	validated := make(map[string]any, len(data))
	for key, value := range data {
		validated[key] = value
	}

	nameValue := validated["name"]
	if nameValue == nil && current != nil {
		nameValue = current["name"]
	}
	name, ok := nameValue.(string)
	if !ok {
		return nil, ErrInvalidVenueName
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidVenueName
	}
	normalized := normalizeVenueName(name)
	if normalized == "all" {
		return nil, ErrReservedVenueName
	}
	validated["name"] = name

	locationID := ""
	locationValue, locationSupplied := data["location_id"]
	if locationSupplied {
		switch value := locationValue.(type) {
		case string:
			locationID = strings.TrimSpace(value)
		case nil:
			locationID = ""
		default:
			if value != firestore.Delete {
				return nil, ErrInvalidLocationReference
			}
		}
	} else if current != nil {
		locationID = optionalString(current, "location_id")
	}
	if locationSupplied && locationValue == firestore.Delete {
		delete(validated, "location_id")
		locationID = ""
	} else if locationID != "" {
		validated["location_id"] = locationID
		locationRef := s.client.Collection(locationsCollection).Doc(locationID)
		locationDoc, err := tx.Get(locationRef)
		if status.Code(err) == codes.NotFound {
			return nil, ErrInvalidLocationReference
		}
		if err != nil {
			return nil, fmt.Errorf("read venue Location reference: %w", err)
		}
		if _, tombstoned := locationDoc.Data()["deleted_on"]; tombstoned {
			return nil, ErrInvalidLocationReference
		}
	}

	if locationID != "" {
		key := s.client.Collection(venueNameKeysCollection).Doc(venueNameKey(locationID, normalized))
		reservation, err := tx.Get(key)
		if err != nil && status.Code(err) != codes.NotFound {
			return nil, fmt.Errorf("read Venue name reservation: %w", err)
		}
		if err == nil {
			reservedVenueID, _ := reservation.Data()["venue_id"].(string)
			if reservedVenueID != venueID {
				return nil, ErrDuplicateVenueName
			}
		}
	}
	return validated, nil
}

func (s *FirestoreSource) prepareVenueWrite(ctx context.Context, tx *firestore.Transaction, venueID string, current map[string]any, changes map[string]any) (map[string]any, map[string]any, error) {
	proposed := make(map[string]any, len(current)+len(changes))
	for key, value := range current {
		proposed[key] = value
	}
	for key, value := range changes {
		proposed[key] = value
	}
	validated, err := s.validateVenueWrite(ctx, tx, venueID, proposed, current)
	if err != nil {
		return nil, nil, err
	}

	finalized := make(map[string]any, len(current)+len(changes))
	for key, value := range current {
		finalized[key] = value
	}
	for key, value := range changes {
		if value == firestore.Delete {
			delete(finalized, key)
		} else {
			finalized[key] = value
		}
	}
	for key, value := range validated {
		if value == firestore.Delete {
			delete(finalized, key)
		} else {
			finalized[key] = value
		}
	}
	return validated, finalized, nil
}

func (s *FirestoreSource) reserveVenueName(ctx context.Context, tx *firestore.Transaction, venueID string, data map[string]any, previous map[string]any) error {
	locationID := optionalString(data, "location_id")
	name, _ := data["name"].(string)
	normalized := normalizeVenueName(name)
	var oldKey *firestore.DocumentRef
	if previous != nil {
		oldLocationID := optionalString(previous, "location_id")
		oldName, _ := previous["name"].(string)
		if oldLocationID != "" && oldName != "" && (oldLocationID != locationID || normalizeVenueName(oldName) != normalized) {
			oldKey = s.client.Collection(venueNameKeysCollection).Doc(venueNameKey(oldLocationID, normalizeVenueName(oldName)))
		}
	}
	var key *firestore.DocumentRef
	reserved := false
	if locationID != "" {
		key = s.client.Collection(venueNameKeysCollection).Doc(venueNameKey(locationID, normalized))
		reservation, err := tx.Get(key)
		if err != nil && status.Code(err) != codes.NotFound {
			return fmt.Errorf("read Venue name reservation: %w", err)
		}
		if err == nil {
			reservedVenueID, _ := reservation.Data()["venue_id"].(string)
			if reservedVenueID != venueID {
				return ErrDuplicateVenueName
			}
			reserved = true
		}
	}
	if oldKey != nil {
		if err := tx.Delete(oldKey); err != nil {
			return fmt.Errorf("release Venue name reservation: %w", err)
		}
	}
	if key == nil || reserved {
		return nil
	}
	if err := tx.Create(key, map[string]any{"venue_id": venueID, "location_id": locationID, "normalized_name": normalized}); err != nil {
		return err
	}
	return nil
}

func (s *FirestoreSource) Get(ctx context.Context, venueID string) (Document, error) {
	doc, err := s.client.Collection(collection).Doc(venueID).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return Document{}, ErrNotFound
		}
		return Document{}, err
	}
	return Document{ID: doc.Ref.ID, Data: doc.Data(), UpdateTime: doc.UpdateTime}, nil
}

func (s *FirestoreSource) Create(ctx context.Context, fields map[string]any) (Document, error) {
	ref := s.client.Collection(collection).NewDoc()
	err := s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		validated, err := s.validateVenueWrite(ctx, tx, ref.ID, fields, nil)
		if err != nil {
			return err
		}
		if err := s.reserveVenueName(ctx, tx, ref.ID, validated, nil); err != nil {
			return err
		}
		if err := tx.Create(ref, validated); err != nil {
			return err
		}
		name, _ := validated["name"].(string)
		return catalogueaudit.Record(ctx, s.client, tx, "venue", ref.ID, name, "create", nil)
	})
	if err != nil {
		return Document{}, err
	}
	doc, err := ref.Get(ctx)
	if err != nil {
		return Document{}, err
	}
	return Document{ID: doc.Ref.ID, Data: doc.Data(), UpdateTime: doc.UpdateTime}, nil
}

func (s *FirestoreSource) Patch(ctx context.Context, venueID string, fields map[string]any) (Document, error) {
	ref := s.client.Collection(collection).Doc(venueID)
	if len(fields) == 0 {
		return Document{}, fmt.Errorf("venue patch is empty")
	}
	err := s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snapshot, err := tx.Get(ref)
		if status.Code(err) == codes.NotFound {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		current := snapshot.Data()
		validated, finalized, err := s.prepareVenueWrite(ctx, tx, venueID, current, fields)
		if err != nil {
			return err
		}
		updates := make([]firestore.Update, 0, len(fields))
		for key, value := range fields {
			if key == "location_id" && value == firestore.Delete {
				updates = append(updates, firestore.Update{Path: key, Value: firestore.Delete})
				continue
			}
			updates = append(updates, firestore.Update{Path: key, Value: validated[key]})
		}
		if err := s.reserveVenueName(ctx, tx, venueID, finalized, current); err != nil {
			return err
		}
		if err := tx.Update(ref, updates); err != nil {
			return err
		}
		fieldsChanged := make([]string, 0, len(fields))
		for field := range fields {
			fieldsChanged = append(fieldsChanged, field)
		}
		name, _ := validated["name"].(string)
		return catalogueaudit.Record(ctx, s.client, tx, "venue", venueID, name, "update", fieldsChanged)
	})
	if err != nil {
		return Document{}, err
	}
	doc, err := ref.Get(ctx)
	if err != nil {
		return Document{}, err
	}
	return Document{ID: doc.Ref.ID, Data: doc.Data(), UpdateTime: doc.UpdateTime}, nil
}

func (s *FirestoreSource) PatchWithBaseline(ctx context.Context, venueID string, fields []FieldUpdate, resolve func(VenueProjection, []FieldUpdate) ([]FieldUpdate, []string, error)) (Document, []string, error) {
	if len(fields) == 0 {
		return Document{}, nil, fmt.Errorf("venue patch is empty")
	}
	if resolve == nil {
		return Document{}, nil, fmt.Errorf("venue patch resolver is required")
	}
	ref := s.client.Collection(collection).Doc(venueID)
	var result Document
	var conflicts []string
	err := s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snapshot, err := tx.Get(ref)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		data := snapshot.Data()
		projection, err := ProjectionFromDocument(Document{ID: snapshot.Ref.ID, Data: data, UpdateTime: snapshot.UpdateTime})
		if err != nil {
			return err
		}
		resolvedFields, currentConflicts, err := resolve(projection, fields)
		if err != nil {
			return err
		}
		conflicts = currentConflicts
		if len(conflicts) > 0 {
			result = Document{ID: snapshot.Ref.ID, Data: data, UpdateTime: snapshot.UpdateTime}
			return nil
		}
		updates := make([]firestore.Update, 0, len(resolvedFields))
		changes := make(map[string]any, len(resolvedFields))
		for _, field := range resolvedFields {
			updates = append(updates, firestore.Update{Path: field.FirestoreField, Value: field.Value})
			changes[field.FirestoreField] = field.Value
		}
		_, resultData, err := s.prepareVenueWrite(ctx, tx, venueID, data, changes)
		if err != nil {
			return err
		}
		result = Document{ID: snapshot.Ref.ID, Data: resultData, UpdateTime: snapshot.UpdateTime}
		if len(updates) == 0 {
			return nil
		}
		if err := s.reserveVenueName(ctx, tx, venueID, resultData, data); err != nil {
			return err
		}
		if err := tx.Update(ref, updates); err != nil {
			return err
		}
		fieldsChanged := make([]string, 0, len(resolvedFields))
		for _, field := range resolvedFields {
			fieldsChanged = append(fieldsChanged, field.APIField)
		}
		name, _ := resultData["name"].(string)
		return catalogueaudit.Record(ctx, s.client, tx, "venue", venueID, name, "update", fieldsChanged)
	})
	if status.Code(err) == codes.NotFound {
		return Document{}, nil, ErrNotFound
	}
	if err != nil {
		return Document{}, nil, err
	}
	if len(conflicts) > 0 {
		return result, conflicts, ErrFieldConflict
	}
	doc, err := ref.Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return Document{}, nil, ErrNotFound
		}
		return Document{}, nil, err
	}
	result = Document{ID: doc.Ref.ID, Data: doc.Data(), UpdateTime: doc.UpdateTime}
	return result, nil, nil
}

func (s *FirestoreSource) SoftDeleteIfUnchanged(ctx context.Context, venueID string, expectedUpdateTime time.Time) (Document, error) {
	ref := s.client.Collection(collection).Doc(venueID)
	var current Document
	err := s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snapshot, err := tx.Get(ref)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		current = Document{ID: snapshot.Ref.ID, Data: snapshot.Data(), UpdateTime: snapshot.UpdateTime}
		if !snapshot.UpdateTime.Equal(expectedUpdateTime) {
			return ErrVersionConflict
		}
		locationID := optionalString(snapshot.Data(), "location_id")
		name, _ := snapshot.Data()["name"].(string)
		if locationID != "" && name != "" {
			key := s.client.Collection(venueNameKeysCollection).Doc(venueNameKey(locationID, normalizeVenueName(name)))
			if err := tx.Delete(key); err != nil {
				return fmt.Errorf("release Venue name reservation: %w", err)
			}
		}
		if err := tx.Update(ref, []firestore.Update{{Path: "deleted_on", Value: firestore.ServerTimestamp}}); err != nil {
			return err
		}
		return catalogueaudit.Record(ctx, s.client, tx, "venue", venueID, name, "delete", nil)
	})
	if status.Code(err) == codes.NotFound {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return current, err
	}
	updated, err := ref.Get(ctx)
	if status.Code(err) == codes.NotFound {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, err
	}
	return Document{ID: updated.Ref.ID, Data: updated.Data(), UpdateTime: updated.UpdateTime}, nil
}

func (s *FirestoreSource) CanManage(ctx context.Context, uid string) (bool, error) {
	if uid == "" {
		return false, nil
	}
	for _, role := range []string{"canManagePubs", "admin"} {
		doc, err := s.client.Collection("roles").Doc(role).Get(ctx)
		if status.Code(err) == codes.NotFound {
			continue
		}
		if err != nil {
			return false, err
		}
		if value, exists := doc.Data()[uid]; exists && value == true {
			return true, nil
		}
	}
	return false, nil
}

func (s *FirestoreSource) ListEventVenues(ctx context.Context) ([]Document, error) {
	docs, err := s.client.Collection(collection).Where("venueType", "==", "event").Documents(ctx).GetAll()
	if err != nil {
		return nil, err
	}
	venues := make([]Document, 0, len(docs))
	for _, doc := range docs {
		venues = append(venues, Document{ID: doc.Ref.ID, Data: doc.Data(), UpdateTime: doc.UpdateTime})
	}
	return venues, nil
}

func (s *FirestoreSource) Watch(ctx context.Context) (ChangeStream, error) {
	return &firestoreChangeStream{iterator: s.client.Collection(collection).Snapshots(ctx)}, nil
}

type firestoreChangeStream struct {
	iterator *firestore.QuerySnapshotIterator
}

func (s *firestoreChangeStream) Next() ([]Change, error) {
	snapshot, err := s.iterator.Next()
	if err != nil {
		if err == iterator.Done {
			return nil, err
		}
		return nil, err
	}
	changes := make([]Change, 0, len(snapshot.Changes))
	for _, change := range snapshot.Changes {
		kind, ok := firestoreChangeKind(change.Kind)
		if !ok {
			continue
		}
		changes = append(changes, Change{Kind: kind, Doc: Document{ID: change.Doc.Ref.ID, Data: change.Doc.Data(), UpdateTime: change.Doc.UpdateTime}})
	}
	return changes, nil
}

func (s *firestoreChangeStream) Stop() {
	s.iterator.Stop()
}

func firestoreChangeKind(kind firestore.DocumentChangeKind) (ChangeKind, bool) {
	switch kind {
	case firestore.DocumentAdded:
		return ChangeAdded, true
	case firestore.DocumentModified:
		return ChangeModified, true
	case firestore.DocumentRemoved:
		return ChangeRemoved, true
	default:
		return 0, false
	}
}
