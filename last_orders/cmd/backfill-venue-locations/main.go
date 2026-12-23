package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/text/cases"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type venueAssignment struct {
	ID         string
	Name       string
	LocationID string
	Tombstoned bool
}

func normalizeVenueName(name string) string {
	return cases.Fold().String(strings.TrimSpace(name))
}

func planVenueAssignments(entries []venueAssignment, targetLocationID string) ([]string, []string) {
	var assignments []string
	var conflicts []string
	targetNames := make(map[string]string)
	for _, entry := range entries {
		if entry.Tombstoned || entry.LocationID != targetLocationID {
			continue
		}
		normalized := normalizeVenueName(entry.Name)
		if normalized == "" {
			continue
		}
		if existingID, exists := targetNames[normalized]; exists && existingID != entry.ID {
			conflicts = append(conflicts, fmt.Sprintf(`%s=duplicate active name "%s" at Location %s`, entry.ID, normalized, targetLocationID))
			continue
		}
		targetNames[normalized] = entry.ID
	}

	for _, entry := range entries {
		if entry.Tombstoned {
			continue
		}
		if entry.LocationID != "" && entry.LocationID != targetLocationID {
			conflicts = append(conflicts, fmt.Sprintf("%s=%s", entry.ID, entry.LocationID))
			continue
		}
		if entry.LocationID == "" {
			normalized := normalizeVenueName(entry.Name)
			if normalized == "all" {
				conflicts = append(conflicts, fmt.Sprintf(`%s=reserved name "all"`, entry.ID))
				continue
			}
			if existingID, exists := targetNames[normalized]; exists && existingID != entry.ID {
				conflicts = append(conflicts, fmt.Sprintf(`%s=duplicate active name "%s" at Location %s`, entry.ID, normalized, targetLocationID))
				continue
			}
			if previousID, exists := targetNames[normalized]; exists && previousID != entry.ID {
				conflicts = append(conflicts, fmt.Sprintf(`%s=duplicate active name "%s" at Location %s`, entry.ID, normalized, targetLocationID))
				continue
			}
			targetNames[normalized] = entry.ID
			assignments = append(assignments, entry.ID)
		}
	}
	if len(conflicts) > 0 {
		return nil, conflicts
	}
	return assignments, nil
}

func main() {
	projectID := flag.String("project", os.Getenv("GOOGLE_CLOUD_PROJECT"), "Firebase/Google Cloud project ID")
	locationID := flag.String("location-id", "", "Explicit active Location ID to assign unassigned Venues to")
	execute := flag.Bool("execute", false, "Perform writes; omitted to dry-run")
	flag.Parse()

	if *projectID == "" {
		fmt.Fprintln(os.Stderr, "-project is required (or set GOOGLE_CLOUD_PROJECT)")
		os.Exit(2)
	}
	if *locationID == "" {
		fmt.Fprintln(os.Stderr, "-location-id is required; this script never guesses a Location ID")
		os.Exit(2)
	}

	ctx := context.Background()
	client, err := firestore.NewClient(ctx, *projectID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create Firestore client: %v\n", err)
		os.Exit(1)
	}
	defer client.Close()

	locationDoc, err := client.Collection("locations").Doc(*locationID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		fmt.Fprintf(os.Stderr, "Location %q does not exist\n", *locationID)
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "read Location %q: %v\n", *locationID, err)
		os.Exit(1)
	}
	if _, tombstoned := locationDoc.Data()["deleted_on"]; tombstoned {
		fmt.Fprintf(os.Stderr, "Location %q is tombstoned\n", *locationID)
		os.Exit(1)
	}

	venueDocuments, err := client.Collection("pubs").Documents(ctx).GetAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "list Venues: %v\n", err)
		os.Exit(1)
	}
	entries := make([]venueAssignment, 0, len(venueDocuments))
	for _, document := range venueDocuments {
		data := document.Data()
		_, tombstoned := data["deleted_on"]
		locationIDValue, _ := data["location_id"].(string)
		nameValue, _ := data["name"].(string)
		entries = append(entries, venueAssignment{ID: document.Ref.ID, Name: nameValue, LocationID: locationIDValue, Tombstoned: tombstoned})
	}

	assignments, conflicts := planVenueAssignments(entries, *locationID)
	if len(conflicts) > 0 {
		fmt.Fprintf(os.Stderr, "Refusing to run: %d active Venue(s) already use a different Location:\n", len(conflicts))
		for _, conflict := range conflicts {
			fmt.Fprintln(os.Stderr, "  "+conflict)
		}
		fmt.Fprintln(os.Stderr, "Resolve these assignments before rerunning; this script does not overwrite them.")
		os.Exit(1)
	}

	fmt.Printf("Dry-run or execution target Location: %s (%d Venue(s) would be assigned)\n", *locationID, len(assignments))
	for _, venueID := range assignments {
		fmt.Printf("  %s\n", venueID)
	}
	if !*execute {
		fmt.Println("No writes performed. Re-run with -execute after review.")
		return
	}

	for start := 0; start < len(assignments); start += 400 {
		end := start + 400
		if end > len(assignments) {
			end = len(assignments)
		}
		err := client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
			for _, venueID := range assignments[start:end] {
				if err := transaction.Update(client.Collection("pubs").Doc(venueID), []firestore.Update{{Path: "location_id", Value: *locationID}}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "commit Venue assignments: %v\n", err)
			os.Exit(1)
		}
	}
	fmt.Printf("Assigned %d active unassigned Venue(s) to Location %s.\n", len(assignments), *locationID)
}
