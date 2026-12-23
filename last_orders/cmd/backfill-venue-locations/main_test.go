package main

import "testing"

func TestPlanVenueAssignments(t *testing.T) {
	entries := []venueAssignment{
		{ID: "unassigned", Name: "Unassigned Venue", LocationID: ""},
		{ID: "target", Name: "Target Venue", LocationID: "cambridge"},
		{ID: "conflict", Name: "Conflict Venue", LocationID: "london"},
		{ID: "tombstoned", Name: "Retired Venue", LocationID: "", Tombstoned: true},
	}

	assignments, conflicts := planVenueAssignments(entries, "cambridge")
	if len(assignments) != 0 {
		t.Fatalf("assignments = %v, want no writes when a conflict exists", assignments)
	}
	if len(conflicts) != 1 || conflicts[0] != "conflict=london" {
		t.Fatalf("conflicts = %v, want [conflict=london]", conflicts)
	}
}

func TestPlanVenueAssignmentsReportsNameConflicts(t *testing.T) {
	entries := []venueAssignment{
		{ID: "reserved", Name: " all ", LocationID: ""},
		{ID: "first", Name: "The Red Lion", LocationID: ""},
		{ID: "duplicate", Name: " THE RED LION ", LocationID: ""},
		{ID: "existing", Name: "The Crown", LocationID: "cambridge"},
		{ID: "duplicate-existing", Name: "THE CROWN", LocationID: ""},
		{ID: "tombstoned", Name: "ALL", LocationID: "", Tombstoned: true},
	}

	assignments, conflicts := planVenueAssignments(entries, "cambridge")
	if len(assignments) != 0 {
		t.Fatalf("assignments=%v, want none because conflicts abort execution", assignments)
	}
	want := []string{
		`reserved=reserved name "all"`,
		`duplicate=duplicate active name "the red lion" at Location cambridge`,
		`duplicate-existing=duplicate active name "the crown" at Location cambridge`,
	}
	if len(conflicts) != len(want) {
		t.Fatalf("conflicts=%v, want %v", conflicts, want)
	}
	for index := range want {
		if conflicts[index] != want[index] {
			t.Fatalf("conflicts[%d]=%q, want %q", index, conflicts[index], want[index])
		}
	}
}

func TestPlanVenueAssignmentsHasNoAssignmentsWhenAlreadyBackfilled(t *testing.T) {
	entries := []venueAssignment{{ID: "target", Name: "Target Venue", LocationID: "cambridge"}, {ID: "tombstoned", Name: "Retired Venue", LocationID: "london", Tombstoned: true}}
	assignments, conflicts := planVenueAssignments(entries, "cambridge")
	if len(assignments) != 0 || len(conflicts) != 0 {
		t.Fatalf("assignments=%v conflicts=%v, want empty", assignments, conflicts)
	}
}
