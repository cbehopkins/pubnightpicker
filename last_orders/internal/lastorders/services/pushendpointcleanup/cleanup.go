package pushendpointcleanup

import (
	"context"
	"fmt"

	"cloud.google.com/go/firestore"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SweepOrphaned deletes endpoint documents whose private user profile is absent.
func SweepOrphaned(ctx context.Context, client *firestore.Client) (int, error) {
	if client == nil {
		return 0, fmt.Errorf("firestore client is required")
	}
	endpoints := client.CollectionGroup("push_endpoints").Documents(ctx)
	defer endpoints.Stop()
	removed := 0
	for {
		endpoint, err := endpoints.Next()
		if err == iterator.Done {
			return removed, nil
		}
		if err != nil {
			return removed, fmt.Errorf("list push endpoints: %w", err)
		}
		endpointCollection := endpoint.Ref.Parent
		if endpointCollection == nil || endpointCollection.ID != "push_endpoints" {
			continue
		}
		userRef := endpointCollection.Parent
		if userRef == nil || userRef.Parent == nil || userRef.Parent.ID != "users" {
			continue
		}
		_, err = userRef.Get(ctx)
		if status.Code(err) == codes.NotFound {
			if _, err := endpoint.Ref.Delete(ctx); err != nil {
				return removed, fmt.Errorf("delete orphan push endpoint: %w", err)
			}
			removed++
			continue
		}
		if err != nil {
			return removed, fmt.Errorf("read private profile for push endpoint owner: %w", err)
		}
	}
}
