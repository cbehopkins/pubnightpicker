package venuecache

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFirestoreWatchCompleteBaselineBeforeDeltas(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	for _, populated := range []bool{false, true} {
		name := "empty"
		if populated {
			name = "populated"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			project := "venue-watch-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
			client, err := firestore.NewClient(ctx, project)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Close() })
			t.Cleanup(func() {
				cleanup, finish := context.WithTimeout(context.Background(), 5*time.Second)
				defer finish()
				for _, venueID := range []string{"first", "second", "third"} {
					if _, err := client.Collection(collection).Doc(venueID).Delete(cleanup); err != nil {
						t.Errorf("delete emulator venue %s: %v", venueID, err)
					}
				}
			})
			want := make(map[string]string)
			if populated {
				for _, venueID := range []string{"first", "second", "third"} {
					venueName := "Venue " + venueID
					if _, err := client.Collection(collection).Doc(venueID).Set(ctx, map[string]any{"name": venueName}); err != nil {
						t.Fatal(err)
					}
					want[venueID] = venueName
				}
			}
			source, err := NewFirestoreSource(client)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := source.Watch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Stop()
			assertFirestoreBaseline(t, stream, want)
			if _, err := client.Collection(collection).Doc("first").Set(ctx, map[string]any{"name": "Changed venue"}); err != nil {
				t.Fatal(err)
			}
			changes, err := stream.Next()
			if err != nil {
				t.Fatal(err)
			}
			kind := ChangeAdded
			if populated {
				kind = ChangeModified
			}
			if len(changes) != 1 || changes[0].Kind != kind || changes[0].Doc.ID != "first" || changes[0].Doc.Data["name"] != "Changed venue" {
				t.Fatalf("first ordered delta = %+v; want changed first venue with kind %d", changes, kind)
			}
			if _, err := client.Collection(collection).Doc("first").Delete(ctx); err != nil {
				t.Fatal(err)
			}
			changes, err = stream.Next()
			if err != nil {
				t.Fatal(err)
			}
			if len(changes) != 1 || changes[0].Kind != ChangeRemoved || changes[0].Doc.ID != "first" {
				t.Fatalf("second ordered delta = %+v; want removed first venue", changes)
			}
			stream.Stop()
			reopened, err := source.Watch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Stop()
			delete(want, "first")
			assertFirestoreBaseline(t, reopened, want)
		})
	}
}

func TestFirestoreSoftDeleteReturnsUpdatedDocument(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	project := "demo-venue-soft-delete-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	venue := client.Collection(collection).Doc("soft-deleted")
	if _, err := venue.Set(ctx, map[string]any{"name": "Soft-deleted venue"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, finish := context.WithTimeout(context.Background(), 5*time.Second)
		defer finish()
		_, _ = venue.Delete(cleanup)
	})
	source, err := NewFirestoreSource(client)
	if err != nil {
		t.Fatal(err)
	}
	before, err := source.Get(ctx, venue.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := source.SoftDeleteIfUnchanged(ctx, venue.ID, before.UpdateTime)
	if err != nil {
		t.Fatalf("soft-delete venue: %v", err)
	}
	deletedOn, ok := updated.Data["deleted_on"].(time.Time)
	if updated.ID != venue.ID || !ok || deletedOn.IsZero() || !updated.UpdateTime.After(before.UpdateTime) {
		t.Fatalf("soft-delete result=%+v; want updated document with deleted_on", updated)
	}
}

func TestFirestoreVenueLocationAndNameValidation(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	project := "demo-venue-location-validation-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	locations := client.Collection(locationsCollection)
	if _, err := locations.Doc("cambridge").Set(ctx, map[string]any{"name": "Cambridge"}); err != nil {
		t.Fatal(err)
	}
	if _, err := locations.Doc("london").Set(ctx, map[string]any{"name": "London"}); err != nil {
		t.Fatal(err)
	}
	if _, err := locations.Doc("retired").Set(ctx, map[string]any{"name": "Retired", "deleted_on": time.Now()}); err != nil {
		t.Fatal(err)
	}

	source, err := NewFirestoreSource(client)
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]any{"venueType": "pub", "address": "1 High Street"}

	cambridge := cloneVenueFields(base)
	cambridge["name"] = "  The Red Lion  "
	cambridge["location_id"] = "cambridge"
	first, err := source.Create(ctx, cambridge)
	if err != nil {
		t.Fatalf("create first Location venue: %v", err)
	}
	if first.Data["name"] != "The Red Lion" {
		t.Fatalf("trimmed venue name = %q, want %q", first.Data["name"], "The Red Lion")
	}

	unchanged, err := source.Patch(ctx, first.ID, map[string]any{"name": "  THE RED LION  ", "location_id": "cambridge"})
	if err != nil {
		t.Fatalf("unchanged Venue edit: %v", err)
	}
	if unchanged.Data["name"] != "THE RED LION" {
		t.Fatalf("unchanged edit name = %q, want trimmed name", unchanged.Data["name"])
	}

	duplicate := cloneVenueFields(base)
	duplicate["name"] = "THE RED LION"
	duplicate["location_id"] = "cambridge"
	if _, err := source.Create(ctx, duplicate); !errors.Is(err, ErrDuplicateVenueName) {
		t.Fatalf("duplicate create error = %v, want ErrDuplicateVenueName", err)
	}

	crossLocation := cloneVenueFields(base)
	crossLocation["name"] = "The Red Lion"
	crossLocation["location_id"] = "london"
	if _, err := source.Create(ctx, crossLocation); err != nil {
		t.Fatalf("same name in different Location: %v", err)
	}

	reserved := cloneVenueFields(base)
	reserved["name"] = " ALL "
	reserved["location_id"] = "cambridge"
	if _, err := source.Create(ctx, reserved); !errors.Is(err, ErrReservedVenueName) {
		t.Fatalf("reserved create error = %v, want ErrReservedVenueName", err)
	}

	invalid := cloneVenueFields(base)
	invalid["name"] = "Missing Location"
	invalid["location_id"] = "missing"
	if _, err := source.Create(ctx, invalid); !errors.Is(err, ErrInvalidLocationReference) {
		t.Fatalf("missing Location error = %v, want ErrInvalidLocationReference", err)
	}

	tombstoned := cloneVenueFields(base)
	tombstoned["name"] = "Retired Location Venue"
	tombstoned["location_id"] = "retired"
	if _, err := source.Create(ctx, tombstoned); !errors.Is(err, ErrInvalidLocationReference) {
		t.Fatalf("tombstoned Location error = %v, want ErrInvalidLocationReference", err)
	}

	legacy := cloneVenueFields(base)
	legacy["name"] = "Legacy Venue"
	if _, err := source.Create(ctx, legacy); err != nil {
		t.Fatalf("legacy unassigned create: %v", err)
	}

	retiredVenue := cloneVenueFields(base)
	retiredVenue["name"] = "Retired Venue Name"
	retiredVenue["location_id"] = "cambridge"
	retiredDocument, err := source.Create(ctx, retiredVenue)
	if err != nil {
		t.Fatalf("create Venue to tombstone: %v", err)
	}
	if _, err := source.SoftDeleteIfUnchanged(ctx, retiredDocument.ID, retiredDocument.UpdateTime); err != nil {
		t.Fatalf("tombstone Venue: %v", err)
	}
	replacement := cloneVenueFields(base)
	replacement["name"] = "Retired Venue Name"
	replacement["location_id"] = "cambridge"
	if _, err := source.Create(ctx, replacement); err != nil {
		t.Fatalf("tombstoned Venue name reuse: %v", err)
	}
}

func TestFirestorePatchAssignsLocationToLegacyVenue(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	project := "demo-venue-location-patch-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	location := client.Collection(locationsCollection).Doc("cambridge")
	otherLocation := client.Collection(locationsCollection).Doc("london")
	venue := client.Collection(collection).Doc("legacy-venue")
	reservation := client.Collection(venueNameKeysCollection).Doc(venueNameKey("cambridge", normalizeVenueName("The Alex")))
	otherReservation := client.Collection(venueNameKeysCollection).Doc(venueNameKey("london", normalizeVenueName("The Alex")))
	renamedReservation := client.Collection(venueNameKeysCollection).Doc(venueNameKey("london", normalizeVenueName("Renamed Venue")))
	createdReservation := client.Collection(venueNameKeysCollection).Doc(venueNameKey("cambridge", normalizeVenueName("New Venue")))
	sharedNameReservation := client.Collection(venueNameKeysCollection).Doc(venueNameKey("cambridge", normalizeVenueName("The Twins")))
	refs := []*firestore.DocumentRef{location, otherLocation, venue, reservation, otherReservation, renamedReservation, createdReservation, sharedNameReservation}
	t.Cleanup(func() {
		cleanup, finish := context.WithTimeout(context.Background(), 15*time.Second)
		defer finish()
		for _, ref := range refs {
			if _, err := ref.Delete(cleanup); err != nil {
				t.Errorf("delete test document: %v", err)
			}
		}
	})
	if _, err := location.Set(ctx, map[string]any{"name": "Cambridge"}); err != nil {
		t.Fatal(err)
	}
	if _, err := otherLocation.Set(ctx, map[string]any{"name": "London"}); err != nil {
		t.Fatal(err)
	}
	if _, err := venue.Set(ctx, map[string]any{"name": "The Alex", "venueType": "pub"}); err != nil {
		t.Fatal(err)
	}
	source, err := NewFirestoreSource(client)
	if err != nil {
		t.Fatal(err)
	}
	unlocatedFirst, err := source.Create(ctx, map[string]any{"name": "The Twins", "venueType": "pub"})
	if err != nil {
		t.Fatalf("create unlocated Venue: %v", err)
	}
	refs = append(refs, client.Collection(collection).Doc(unlocatedFirst.ID))
	unlocatedSecond, err := source.Create(ctx, map[string]any{"name": " the twins ", "venueType": "pub"})
	if err != nil {
		t.Fatalf("create duplicate unlocated Venue: %v", err)
	}
	refs = append(refs, client.Collection(collection).Doc(unlocatedSecond.ID))
	sharedFields := []FieldUpdate{{APIField: "location_id", FirestoreField: "location_id", Value: "cambridge"}}
	if _, _, err := source.PatchWithBaseline(ctx, unlocatedFirst.ID, sharedFields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	}); err != nil {
		t.Fatalf("assign Location to first same-name Venue: %v", err)
	}
	if _, _, err := source.PatchWithBaseline(ctx, unlocatedSecond.ID, sharedFields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	}); !errors.Is(err, ErrDuplicateVenueName) {
		t.Fatalf("assign Location to duplicate unlocated Venue error = %v, want ErrDuplicateVenueName", err)
	}
	stillUnlocated, err := source.Get(ctx, unlocatedSecond.ID)
	if err != nil {
		t.Fatalf("read Venue after rejected Location assignment: %v", err)
	}
	if _, assigned := stillUnlocated.Data["location_id"]; assigned {
		t.Fatalf("rejected Location assignment persisted: %+v", stillUnlocated.Data)
	}
	sharedReservationSnapshot, err := sharedNameReservation.Get(ctx)
	if err != nil {
		t.Fatalf("read same-name reservation after rejected assignment: %v", err)
	}
	if sharedReservationSnapshot.Data()["venue_id"] != unlocatedFirst.ID {
		t.Fatalf("same-name reservation after rejected assignment = %v, err=%v; want first Venue %s", sharedReservationSnapshot.Data(), err, unlocatedFirst.ID)
	}
	fields := []FieldUpdate{{APIField: "location_id", FirestoreField: "location_id", Value: "cambridge"}}
	updated, _, err := source.PatchWithBaseline(ctx, venue.ID, fields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	})
	if err != nil {
		t.Fatalf("assign Location to legacy Venue: %v", err)
	}
	if updated.Data["location_id"] != "cambridge" {
		t.Fatalf("updated Location = %v, want cambridge", updated.Data["location_id"])
	}
	if _, err := reservation.Get(ctx); err != nil {
		t.Fatalf("read Venue name reservation: %v", err)
	}

	fields[0].Value = "london"
	updated, _, err = source.PatchWithBaseline(ctx, venue.ID, fields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	})
	if err != nil || updated.Data["location_id"] != "london" {
		t.Fatalf("move Venue to London: location=%v err=%v", updated.Data["location_id"], err)
	}
	if _, err := reservation.Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("old reservation error = %v, want not found", err)
	}
	if _, err := otherReservation.Get(ctx); err != nil {
		t.Fatalf("read new Location reservation: %v", err)
	}

	noteFields := []FieldUpdate{{APIField: "notes", FirestoreField: "notes", Value: "keep Location"}}
	updated, _, err = source.PatchWithBaseline(ctx, venue.ID, noteFields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	})
	if err != nil || updated.Data["location_id"] != "london" {
		t.Fatalf("omitted Location edit: location=%v err=%v; want london", updated.Data["location_id"], err)
	}

	if _, err := source.Patch(ctx, venue.ID, map[string]any{"name": "Renamed Venue"}); err != nil {
		t.Fatalf("rename Venue: %v", err)
	}
	if _, err := otherReservation.Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("old name reservation error = %v, want not found", err)
	}
	if _, err := renamedReservation.Get(ctx); err != nil {
		t.Fatalf("read renamed Venue reservation: %v", err)
	}

	clearFields := []FieldUpdate{{APIField: "location_id", FirestoreField: "location_id", Value: firestore.Delete}}
	cleared, _, err := source.PatchWithBaseline(ctx, venue.ID, clearFields, func(_ VenueProjection, fields []FieldUpdate) ([]FieldUpdate, []string, error) {
		return fields, nil, nil
	})
	if err != nil {
		t.Fatalf("clear Venue Location: %v", err)
	}
	if _, assigned := cleared.Data["location_id"]; assigned {
		t.Fatalf("cleared Venue still has a Location: %+v", cleared.Data)
	}
	if _, tombstoned := cleared.Data["deleted_on"]; tombstoned {
		t.Fatalf("clearing Venue Location tombstoned the Venue: %+v", cleared.Data)
	}
	if _, err := renamedReservation.Get(ctx); status.Code(err) != codes.NotFound {
		t.Fatalf("cleared Venue reservation error = %v, want not found", err)
	}
	reusedName, err := source.Create(ctx, map[string]any{"name": " RENAMED VENUE ", "venueType": "pub", "location_id": "london"})
	if err != nil {
		t.Fatalf("reuse Venue name after clearing Location: %v", err)
	}
	refs = append(refs, client.Collection(collection).Doc(reusedName.ID))

	created, err := source.Create(ctx, map[string]any{"name": "New Venue", "venueType": "pub", "location_id": "cambridge"})
	if err != nil {
		t.Fatalf("create assigned Venue: %v", err)
	}
	refs = append(refs, client.Collection(collection).Doc(created.ID))
	if _, err := createdReservation.Get(ctx); err != nil {
		t.Fatalf("read created Venue reservation: %v", err)
	}
	if _, err := source.Create(ctx, map[string]any{"name": " NEW VENUE ", "venueType": "pub", "location_id": "cambridge"}); !errors.Is(err, ErrDuplicateVenueName) {
		t.Fatalf("duplicate Venue create error = %v, want ErrDuplicateVenueName", err)
	}
}

func cloneVenueFields(fields map[string]any) map[string]any {
	cloned := make(map[string]any, len(fields))
	for key, value := range fields {
		cloned[key] = value
	}
	return cloned
}

func assertFirestoreBaseline(t *testing.T, stream ChangeStream, want map[string]string) {
	t.Helper()
	changes, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != len(want) {
		t.Fatalf("baseline contains %d documents; want %d", len(changes), len(want))
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		name, exists := want[change.Doc.ID]
		if !exists || seen[change.Doc.ID] || change.Kind != ChangeAdded || change.Doc.Data["name"] != name {
			t.Fatalf("unexpected baseline change: %+v", change)
		}
		seen[change.Doc.ID] = true
	}
}
