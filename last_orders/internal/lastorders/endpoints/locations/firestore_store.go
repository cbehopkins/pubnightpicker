package locations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"last_orders/internal/lastorders/components/catalogueaudit"
	"last_orders/internal/lastorders/components/globaladmin"

	"cloud.google.com/go/firestore"
	"golang.org/x/text/cases"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var ErrInvalidName = errors.New("Location name must be non-empty")

const (
	locationsCollection        = "locations"
	locationNameKeysCollection = "location_name_keys"
	locationEditPermission     = "canEditLocations"
)

type FirestoreStore struct {
	client *firestore.Client
}

func NewFirestoreStore(client *firestore.Client) (*FirestoreStore, error) {
	if client == nil {
		return nil, errors.New("firestore client is required")
	}
	return &FirestoreStore{client: client}, nil
}

func normalizeLocationName(name string) string {
	return cases.Fold().String(strings.TrimSpace(name))
}

func validateLocationName(name string) (string, string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", "", ErrInvalidName
	}
	normalized := normalizeLocationName(trimmed)
	if normalized == "all" {
		return "", "", ErrReservedName
	}
	return trimmed, normalized, nil
}

func (store *FirestoreStore) List(ctx context.Context) ([]Location, error) {
	documents, err := store.client.Collection(locationsCollection).Documents(ctx).GetAll()
	if err != nil {
		return nil, fmt.Errorf("list Locations: %w", err)
	}
	locations := make([]Location, 0, len(documents))
	for _, document := range documents {
		location, err := locationFromDocument(document)
		if err != nil {
			return nil, err
		}
		if location.DeletedAt == nil {
			locations = append(locations, location)
		}
	}
	sort.Slice(locations, func(i, j int) bool {
		left, right := normalizeLocationName(locations[i].Name), normalizeLocationName(locations[j].Name)
		if left == right {
			return locations[i].ID < locations[j].ID
		}
		return left < right
	})
	return locations, nil
}

func (store *FirestoreStore) Get(ctx context.Context, id string) (Location, error) {
	document, err := store.client.Collection(locationsCollection).Doc(id).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return Location{}, ErrNotFound
	}
	if err != nil {
		return Location{}, fmt.Errorf("get Location: %w", err)
	}
	return locationFromDocument(document)
}

func (store *FirestoreStore) CanEdit(ctx context.Context, uid string) (bool, error) {
	roles := store.client.Collection("roles")
	adminDocument, err := roles.Doc("admin").Get(ctx)
	if status.Code(err) != codes.NotFound && err != nil {
		return false, fmt.Errorf("read global administrator grants: %w", err)
	}
	if err == nil && globaladmin.HasGrant(adminDocument.Data(), uid) {
		return true, nil
	}
	permissionDocument, err := roles.Doc(locationEditPermission).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read Location-management grants: %w", err)
	}
	return permissionDocument.Data()[uid] == true, nil
}

func (store *FirestoreStore) Create(ctx context.Context, write Write) (Location, error) {
	name, normalized, err := validateLocationName(write.Name)
	if err != nil {
		return Location{}, err
	}
	mapURL, err := validateOptionalMapURL(write.MapURL)
	if err != nil {
		return Location{}, err
	}
	locationReference := store.client.Collection(locationsCollection).NewDoc()
	nameReference := store.nameReference(normalized)
	location := Location{ID: locationReference.ID, Name: name, MapURL: mapURL}
	err = store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		_, err := transaction.Get(nameReference)
		if status.Code(err) == codes.NotFound {
			if err := transaction.Create(locationReference, locationData(location)); err != nil {
				return err
			}
			if err := transaction.Create(nameReference, nameReservation(location.ID, normalized)); err != nil {
				return err
			}
			return catalogueaudit.Record(ctx, store.client, transaction, "location", location.ID, location.Name, "create", nil)
		}
		if err != nil {
			return fmt.Errorf("check Location name: %w", err)
		}
		return ErrDuplicateName
	})
	if err != nil {
		return Location{}, err
	}
	return location, nil
}

func (store *FirestoreStore) Update(ctx context.Context, id string, patch Patch) (Location, error) {
	locationReference := store.client.Collection(locationsCollection).Doc(id)
	var updated Location
	err := store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		document, err := transaction.Get(locationReference)
		if status.Code(err) == codes.NotFound {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Location for update: %w", err)
		}
		current, err := locationFromDocument(document)
		if err != nil {
			return err
		}
		if current.DeletedAt != nil {
			return ErrNotFound
		}

		name := current.Name
		if patch.Name != nil {
			name = *patch.Name
		}
		name, normalized, err := validateLocationName(name)
		if err != nil {
			return err
		}
		oldNormalized := normalizeLocationName(current.Name)
		oldNameReference := store.nameReference(oldNormalized)
		newNameReference := store.nameReference(normalized)
		oldReservation, oldErr := transaction.Get(oldNameReference)
		if status.Code(oldErr) != codes.NotFound && oldErr != nil {
			return fmt.Errorf("read current Location name reservation: %w", oldErr)
		}
		var newReservation *firestore.DocumentSnapshot
		newNameMissing := false
		if normalized != oldNormalized {
			newReservation, err = transaction.Get(newNameReference)
			if status.Code(err) == codes.NotFound {
				newNameMissing = true
			} else if err != nil {
				return fmt.Errorf("check updated Location name: %w", err)
			}
			if !newNameMissing && newReservation.Data()["location_id"] != id {
				return ErrDuplicateName
			}
		} else if oldErr == nil && oldReservation.Data()["location_id"] != id {
			return ErrDuplicateName
		}

		updates := make([]firestore.Update, 0, 3)
		changedFields := make([]string, 0, 2)
		if patch.Name != nil {
			if current.Name != name {
				changedFields = append(changedFields, "name")
			}
			updates = append(updates, firestore.Update{Path: "name", Value: name})
			current.Name = name
		}
		if patch.ClearMapURL {
			if current.MapURL != nil {
				changedFields = append(changedFields, "map_url")
			}
			updates = append(updates, firestore.Update{Path: "map_url", Value: firestore.Delete})
			current.MapURL = nil
		} else if patch.MapURL != nil {
			mapURL, err := validateOptionalMapURL(patch.MapURL)
			if err != nil {
				return err
			}
			if current.MapURL == nil || *current.MapURL != *mapURL {
				changedFields = append(changedFields, "map_url")
			}
			updates = append(updates, firestore.Update{Path: "map_url", Value: *mapURL})
			current.MapURL = mapURL
		}
		if len(updates) == 0 {
			return ErrInvalidPatch
		}
		if err := transaction.Update(locationReference, updates); err != nil {
			return err
		}
		if normalized != oldNormalized {
			if newNameMissing {
				if err := transaction.Create(newNameReference, nameReservation(id, normalized)); err != nil {
					return err
				}
			}
			if oldErr == nil && oldReservation.Data()["location_id"] == id {
				if err := transaction.Delete(oldNameReference); err != nil {
					return err
				}
			}
		} else if status.Code(oldErr) == codes.NotFound {
			if err := transaction.Create(oldNameReference, nameReservation(id, normalized)); err != nil {
				return err
			}
		}
		updated = current
		if len(changedFields) > 0 {
			return catalogueaudit.Record(ctx, store.client, transaction, "location", id, current.Name, "update", changedFields)
		}
		return nil
	})
	if err != nil {
		return Location{}, err
	}
	return updated, nil
}

func (store *FirestoreStore) Delete(ctx context.Context, id string) error {
	reference := store.client.Collection(locationsCollection).Doc(id)
	return store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		document, err := transaction.Get(reference)
		if status.Code(err) == codes.NotFound {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Location for deletion: %w", err)
		}
		if _, deleted := document.Data()["deleted_on"]; deleted {
			return nil
		}
		if err := transaction.Update(reference, []firestore.Update{{Path: "deleted_on", Value: firestore.ServerTimestamp}}); err != nil {
			return err
		}
		name, _ := document.Data()["name"].(string)
		return catalogueaudit.Record(ctx, store.client, transaction, "location", id, name, "delete", nil)
	})
}

func (store *FirestoreStore) nameReference(normalized string) *firestore.DocumentRef {
	digest := sha256.Sum256([]byte(normalized))
	key := hex.EncodeToString(digest[:])
	return store.client.Collection(locationNameKeysCollection).Doc(key)
}

func locationData(location Location) map[string]any {
	data := map[string]any{"name": location.Name}
	if location.MapURL != nil {
		data["map_url"] = *location.MapURL
	}
	return data
}

func nameReservation(locationID, normalized string) map[string]any {
	return map[string]any{"location_id": locationID, "normalized_name": normalized}
}

func locationFromDocument(document *firestore.DocumentSnapshot) (Location, error) {
	data := document.Data()
	name, ok := data["name"].(string)
	if !ok || strings.TrimSpace(name) == "" {
		return Location{}, fmt.Errorf("Location %q has an invalid name", document.Ref.ID)
	}
	location := Location{ID: document.Ref.ID, Name: name}
	if mapURL, ok := data["map_url"]; ok {
		value, valid := mapURL.(string)
		if !valid {
			return Location{}, fmt.Errorf("Location %q has an invalid map_url", document.Ref.ID)
		}
		location.MapURL = &value
	}
	if raw, ok := data["deleted_on"]; ok {
		deletedAt, valid := raw.(time.Time)
		if !valid {
			return Location{}, fmt.Errorf("Location %q has an invalid deleted_on", document.Ref.ID)
		}
		deletedAt = deletedAt.UTC()
		location.DeletedAt = &deletedAt
	}
	return location, nil
}

func validateOptionalMapURL(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := url.ParseRequestURI(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("map_url must be an absolute URL")
	}
	return &trimmed, nil
}
