package groups

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestFirestoreSettingsPatchClearsAndPreservesOtherFields(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(hostname)
	if hostname != "localhost" && (ip == nil || !ip.IsLoopback()) {
		t.Fatalf("Firestore emulator host %q is not loopback", host)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, fmt.Sprintf("demo-group-settings-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	group := client.Collection("groups").Doc("group-a")
	if _, err := group.Set(ctx, map[string]any{
		"name":                   "Group A",
		"permissions":            map[string]any{"admin": map[string]any{"group-admin": true}},
		"meet_complete_template": "Initial template",
		"unrelated":              "keep-me",
	}); err != nil {
		t.Fatal(err)
	}
	other := client.Collection("groups").Doc("group-b")
	if _, err := other.Set(ctx, map[string]any{"meet_complete_template": "Other template"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("roles").Doc("admin").Set(ctx, map[string]any{"global-admin": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("locations").Doc("location-active").Set(ctx, map[string]any{"name": "Active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("locations").Doc("location-tombstone").Set(ctx, map[string]any{"name": "Retired", "deleted_on": time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}

	store, err := NewFirestoreSettingsStore(client)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := store.CanManage(ctx, "group-admin", "group-a")
	if err != nil || !allowed {
		t.Fatalf("group admin allowed=%v err=%v", allowed, err)
	}
	allowed, err = store.CanManage(ctx, "global-admin", "group-a")
	if err != nil || !allowed {
		t.Fatalf("global admin allowed=%v err=%v", allowed, err)
	}

	updated, err := store.Patch(ctx, "group-a", SettingsPatch{
		MeetCompleteTemplate: ptr("New template"),
		DefaultLocationID:    ptr("location-active"),
		AutomaticMeetCompletionSchedule: &AutomaticMeetCompletionSchedule{
			Frequency: "monthly", Interval: 1, Time: "17:15", Timezone: "UTC", MonthDay: intPtr(28),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.MeetCompleteTemplate == nil || *updated.MeetCompleteTemplate != "New template" {
		t.Fatalf("updated template = %#v", updated.MeetCompleteTemplate)
	}
	if updated.DefaultLocationID == nil || *updated.DefaultLocationID != "location-active" {
		t.Fatalf("default location = %#v", updated.DefaultLocationID)
	}
	if updated.AutomaticMeetCompletionSchedule == nil || updated.AutomaticMeetCompletionSchedule.MonthDay == nil || *updated.AutomaticMeetCompletionSchedule.MonthDay != 28 {
		t.Fatalf("updated schedule = %#v", updated.AutomaticMeetCompletionSchedule)
	}
	resolved, err := store.GetDefaultLocation(ctx, "group-a")
	if err != nil || resolved == nil || *resolved != "location-active" {
		t.Fatalf("resolved default=%v err=%v, want location-active", resolved, err)
	}
	if _, err := group.Update(ctx, []firestore.Update{{Path: defaultLocationField, Value: "location-tombstone"}}); err != nil {
		t.Fatal(err)
	}
	resolved, err = store.GetDefaultLocation(ctx, "group-a")
	if err != nil || resolved != nil {
		t.Fatalf("tombstoned default=%v err=%v, want fallback nil", resolved, err)
	}
	for _, invalidID := range []string{"location-tombstone", "location-unknown"} {
		if _, err := store.Patch(ctx, "group-a", SettingsPatch{DefaultLocationID: ptr(invalidID)}); err != ErrInvalidLocationReference {
			t.Fatalf("invalid Location %q error=%v, want %v", invalidID, err, ErrInvalidLocationReference)
		}
	}
	cleared, err := store.Patch(ctx, "group-a", SettingsPatch{ClearMeetCompleteTemplate: true, ClearDefaultLocation: true, ClearAutomaticMeetCompletionSchedule: true})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.MeetCompleteTemplate != nil {
		t.Fatalf("cleared template = %#v, want omitted", cleared.MeetCompleteTemplate)
	}
	if cleared.DefaultLocationID != nil {
		t.Fatalf("cleared default = %#v, want omitted", cleared.DefaultLocationID)
	}
	if cleared.AutomaticMeetCompletionSchedule != nil {
		t.Fatalf("cleared schedule = %#v, want omitted", cleared.AutomaticMeetCompletionSchedule)
	}

	data, err := group.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Data()["unrelated"] != "keep-me" {
		t.Fatalf("unrelated field changed: %#v", data.Data())
	}
	if _, exists := data.Data()["meet_complete_template"]; exists {
		t.Fatalf("cleared template remains in Firestore: %#v", data.Data())
	}
	if _, exists := data.Data()[automaticMeetCompletionScheduleField]; exists {
		t.Fatalf("cleared schedule remains in Firestore: %#v", data.Data())
	}
	otherData, err := other.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if otherData.Data()["meet_complete_template"] != "Other template" {
		t.Fatalf("other Group changed: %#v", otherData.Data())
	}
}

func intPtr(value int) *int {
	return &value
}
