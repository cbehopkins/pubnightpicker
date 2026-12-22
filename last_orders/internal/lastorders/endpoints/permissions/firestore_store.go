package permissions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"
	"last_orders/internal/lastorders/components/globaladmin"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type FirestoreStore struct {
	client *firestore.Client
}

func NewFirestoreStore(client *firestore.Client) (*FirestoreStore, error) {
	if client == nil {
		return nil, fmt.Errorf("firestore client is required")
	}
	return &FirestoreStore{client: client}, nil
}

func (store *FirestoreStore) Watch(ctx context.Context, uid string, update func(Permissions) error) error {
	iterator := store.client.Collection("roles").Snapshots(ctx)
	defer iterator.Stop()
	for {
		snapshot, err := iterator.Next()
		if err != nil {
			return err
		}
		documents, err := snapshot.Documents.GetAll()
		if err != nil {
			return err
		}
		roleGrants := make(map[string]map[string]any, len(documents))
		for _, document := range documents {
			roleGrants[document.Ref.ID] = document.Data()
		}
		if err := update(effectivePermissions(uid, roleGrants)); err != nil {
			return err
		}
	}
}

func (store *FirestoreStore) ListExplicitGrants(ctx context.Context) (map[string]map[string]bool, error) {
	documents, err := store.client.Collection("roles").Documents(ctx).GetAll()
	if err != nil {
		return nil, fmt.Errorf("read role grants: %w", err)
	}
	grants := make(map[string]map[string]bool, len(documents))
	for _, document := range documents {
		grants[document.Ref.ID] = explicitGrantMembers(document.Data())
	}
	return grants, nil
}

func explicitGrantMembers(values map[string]any) map[string]bool {
	members := make(map[string]bool)
	for uid, value := range values {
		if value == true {
			members[uid] = true
		}
	}
	return members
}

func effectivePermissions(uid string, roleGrants map[string]map[string]any) Permissions {
	permissions := map[string]bool{
		"admin": false, "canChat": false, "canVote": false,
		"canAddPubToPoll": false, "canCreatePoll": false,
		"canCompletePoll": false, "canManagePubs": false,
		"canShowVoters": false, "canDeleteAnyMessage": false,
		"canEditLocations": false,
	}
	for role, grants := range roleGrants {
		permissions[role] = grants[uid] == true
	}
	if permissions["admin"] {
		for role := range permissions {
			permissions[role] = true
		}
	}
	return Permissions{Permissions: permissions}
}

func (store *FirestoreStore) SetExplicitGrant(ctx context.Context, actorUID, role, uid string, granted bool) error {
	if actorUID == "" || role == "" || uid == "" {
		return errors.New("role grant identity is required")
	}
	roles := store.client.Collection("roles")
	adminRef := roles.Doc("admin")
	roleRef := roles.Doc(role)
	return store.client.RunTransaction(ctx, func(ctx context.Context, transaction *firestore.Transaction) error {
		adminDocument, err := transaction.Get(adminRef)
		if status.Code(err) == codes.NotFound {
			return ErrNotGlobalAdmin
		}
		if err != nil {
			return fmt.Errorf("read global administrator grants: %w", err)
		}
		adminGrants := adminDocument.Data()
		if !globaladmin.HasGrant(adminGrants, actorUID) {
			return ErrNotGlobalAdmin
		}
		if err := deletionguard.Check(ctx, transaction, store.client, uid, time.Now().UTC()); err != nil {
			return err
		}
		var roleDocument *firestore.DocumentSnapshot
		if role == "admin" {
			roleDocument = adminDocument
		} else {
			roleDocument, err = transaction.Get(roleRef)
			if status.Code(err) != codes.NotFound && err != nil {
				return fmt.Errorf("read role grants: %w", err)
			}
		}
		if !granted && role == "admin" {
			if err := globaladmin.EnsureCanRemove(adminGrants, uid); err != nil {
				return err
			}
		}
		field := firestore.FieldPath{uid}
		if granted {
			return transaction.Set(roleRef, map[string]any{uid: true}, firestore.MergeAll)
		}
		if roleDocument == nil || !roleDocument.Exists() {
			return nil
		}
		return transaction.Update(roleRef, []firestore.Update{{FieldPath: field, Value: firestore.Delete}})
	})
}
