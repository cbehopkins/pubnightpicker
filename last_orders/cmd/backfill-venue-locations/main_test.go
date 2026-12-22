package main

import "testing"

func TestPlanVenueAssignments(t *testing.T) {
	entries := []venueAssignment{
		{ID: "unassigned", LocationID: ""},
		{ID: "target", LocationID: "cambridge"},
		{ID: "conflict", LocationID: "london"},
		{ID: "tombstoned", LocationID: "", Tombstoned: true},
	}

	assignments, conflicts := planVenueAssignments(entries, "cambridge")
	if len(assignments) != 1 || assignments[0] != "unassigned" {
		t.Fatalf("assignments = %v, want [unassigned]", assignments)
	}
	if len(conflicts) != 1 || conflicts[0] != "conflict=london" {
		t.Fatalf("conflicts = %v, want [conflict=london]", conflicts)
	}
}

func TestPlanVenueAssignmentsHasNoAssignmentsWhenAlreadyBackfilled(t *testing.T) {
	entries := []venueAssignment{{ID: "target", LocationID: "cambridge"}, {ID: "tombstoned", LocationID: "london", Tombstoned: true}}
	assignments, conflicts := planVenueAssignments(entries, "cambridge")
	if len(assignments) != 0 || len(conflicts) != 0 {
		t.Fatalf("assignments=%v conflicts=%v, want empty", assignments, conflicts)
	}
}
