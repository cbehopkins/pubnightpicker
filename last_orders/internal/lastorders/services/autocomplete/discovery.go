package autocomplete

import (
	"context"
	"fmt"
	"log/slog"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/components/idempotency"
	"last_orders/internal/lastorders/components/meetcache"
	"last_orders/internal/lastorders/truths"
)

const HandlerDiscovery cellar.HandlerName = "autocomplete.discovery"

const discoveryComponent = "autocomplete.discovery"

type DiscoveryHandler struct {
	Source Source
	Logger *slog.Logger
}

func (handler DiscoveryHandler) Handle(ctx context.Context, truth truths.ScheduledPollAutoCompleteDiscovery) cellar.Result {
	if handler.Source == nil {
		return cellar.ErrorResult{Message: "autocomplete source is nil"}
	}
	if truth.GroupID == "" || truth.ObservedOn == "" {
		return cellar.Complete{}
	}
	docs, err := handler.Source.ListOpenPollsThrough(ctx, truth.GroupID, truth.ObservedOn)
	if err != nil {
		return cellar.ErrorResult{Message: "list eligible polls", Err: err}
	}
	requests := make([]cellar.CellRequest, 0, len(docs))
	for _, doc := range docs {
		pollTruth, err := discoveredTruth(doc, truth.GroupID, truth.ObservedOn)
		if err != nil {
			return cellar.ErrorResult{Message: "decode eligible poll", Err: err}
		}
		envelope, err := truths.NewEnvelope(truths.PollAutoCompletionDueFanout, pollTruth)
		if err != nil {
			return cellar.ErrorResult{Message: "marshal poll auto-completion truth", Err: err}
		}
		request, err := idempotency.NewCellRequest(discoveryComponent, pollTruth.Identity(), envelope)
		if err != nil {
			return cellar.ErrorResult{Message: "build poll auto-completion idempotency cell", Err: err}
		}
		requests = append(requests, request)
	}
	if handler.Logger != nil {
		handler.Logger.Info("auto-completion discovery found eligible polls", "observed_on", truth.ObservedOn, "count", len(requests))
	}
	return cellar.Complete{NewCells: requests}
}

func discoveredTruth(doc Document, groupID, observedOn string) (truths.PollAutoCompletionDue, error) {
	if doc.ID == "" {
		return truths.PollAutoCompletionDue{}, fmt.Errorf("poll document is nil")
	}
	date, ok := doc.Data["date"].(string)
	if !ok || date == "" {
		return truths.PollAutoCompletionDue{}, fmt.Errorf("poll %q date is invalid", doc.ID)
	}
	selectedVenueID, _ := doc.Data["selected"].(string)
	completed := meetcache.VotingComplete(doc.ID, selectedVenueID)
	if completed {
		return truths.PollAutoCompletionDue{}, fmt.Errorf("poll %q is already complete", doc.ID)
	}
	return truths.PollAutoCompletionDue{Poll: truths.PollAutoCompletionSnapshot{
		GroupID: groupID, PollID: doc.ID, PollDate: date, Completed: completed, VenueIDs: venueIDs(doc.Data["pubs"]), ObservedOn: observedOn,
	}}, nil
}
