// Package autocompletetest provides an in-memory stand-in for autocomplete.Source.
// It exists only to support tests; production code must bind to a Firestore source.
package autocompletetest

import (
	"context"
	"fmt"
	"sync"

	"last_orders/internal/lastorders/services/autocomplete"
)

// Source is an in-memory poll store. Reads of documents a test has not seeded fail
// loudly rather than returning empty state.
type Source struct {
	mu         sync.Mutex
	PollsSince string
	Polls      map[string]map[string]any
	Votes      map[string]map[string]any
	Venues     map[string]map[string]any
	Audits     []autocomplete.AuditEntry
}

func New() *Source {
	return &Source{
		Polls:  map[string]map[string]any{},
		Votes:  map[string]map[string]any{},
		Venues: map[string]map[string]any{},
	}
}

func (s *Source) SeedPoll(pollID string, data map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Polls[pollID] = data
}

func (s *Source) ListOpenPollsThrough(_ context.Context, groupID, observedOn string) ([]autocomplete.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	open := make([]autocomplete.Document, 0, len(s.Polls))
	for pollID, data := range s.Polls {
		selectedVenueID, _ := data["selected"].(string)
		if selectedVenueID != "" {
			continue
		}
		pollGroupID, _ := data["groupId"].(string)
		if pollGroupID != groupID {
			continue
		}
		if pollDate, _ := data["date"].(string); pollDate < s.PollsSince || pollDate > observedOn {
			continue
		}
		open = append(open, autocomplete.Document{ID: pollID, Data: data})
	}
	return open, nil
}

func (s *Source) GetPoll(_ context.Context, pollID string) (autocomplete.Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.Polls[pollID]
	if !ok {
		return autocomplete.Document{}, fmt.Errorf("autocompletetest: poll %q not seeded", pollID)
	}
	snapshot := make(map[string]any, len(data))
	for key, value := range data {
		snapshot[key] = value
	}
	return autocomplete.Document{ID: pollID, Data: snapshot}, nil
}

func (s *Source) GetVotes(_ context.Context, pollID string) (autocomplete.Document, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.Votes[pollID]
	if !ok {
		return autocomplete.Document{}, false, nil
	}
	return autocomplete.Document{ID: pollID, Data: data}, true, nil
}

func (s *Source) GetVenue(_ context.Context, venueID string) (autocomplete.Document, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.Venues[venueID]
	if !ok {
		return autocomplete.Document{}, false, nil
	}
	return autocomplete.Document{ID: venueID, Data: data}, true, nil
}

func (s *Source) CompletePoll(_ context.Context, pollID, selectedVenueID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.Polls[pollID]
	if !ok {
		return false, fmt.Errorf("autocompletetest: poll %q not seeded", pollID)
	}
	currentSelectedVenueID, _ := data["selected"].(string)
	if currentSelectedVenueID != "" {
		return false, nil
	}
	data["selected"] = selectedVenueID
	delete(data, "completed")
	delete(data, "completedByUid")
	return true, nil
}

func (s *Source) WriteCompletionAudit(_ context.Context, entry autocomplete.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Audits = append(s.Audits, entry)
	return nil
}
