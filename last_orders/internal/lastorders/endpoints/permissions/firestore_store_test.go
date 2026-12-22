package permissions

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"last_orders/internal/lastorders/components/deletionguard"

	"cloud.google.com/go/firestore"
)

func TestEffectivePermissionsRequireTrueAndGlobalAdminsInheritEveryRole(t *testing.T) {
	roleGrants := map[string]map[string]any{
		"admin":                 {"administrator": true, "ordinary-user": false},
		"canChat":               {"ordinary-user": true, "administrator": false},
		"canVote":               {"ordinary-user": "true"},
		"groupScopedPermission": {"ordinary-user": false},
		"futurePermission":      {"administrator": false},
	}

	ordinary := effectivePermissions("ordinary-user", roleGrants).Permissions
	if !ordinary["canChat"] || ordinary["canVote"] || ordinary["admin"] || ordinary["groupScopedPermission"] {
		t.Fatalf("ordinary effective permissions = %#v, want only strict-true canChat", ordinary)
	}

	administrator := effectivePermissions("administrator", roleGrants).Permissions
	for _, permission := range []string{"admin", "canChat", "canVote", "canEditLocations", "groupScopedPermission", "futurePermission"} {
		if !administrator[permission] {
			t.Errorf("administrator permission %q = false, want inherited true", permission)
		}
	}
}

func TestExplicitGrantMembersIncludesOnlyStrictTrue(t *testing.T) {
	members := explicitGrantMembers(map[string]any{
		"granted": true,
		"false":   false,
		"string":  "true",
	})
	if len(members) != 1 || members["granted"] != true {
		t.Fatalf("explicit members = %#v, want only granted=true", members)
	}
}

func TestFirestoreStoreBlocksRoleChangesDuringAccountDeletion(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
	hostname, _, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	address := net.ParseIP(hostname)
	if hostname != "localhost" && (address == nil || !address.IsLoopback()) {
		t.Fatalf("Firestore emulator host %q is not loopback", host)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := firestore.NewClient(ctx, fmt.Sprintf("demo-role-permissions-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if _, err := client.Collection("roles").Doc("admin").Set(ctx, map[string]any{"actor": true}); err != nil {
		t.Fatal(err)
	}
	role := client.Collection("roles").Doc("canChat")
	if _, err := role.Set(ctx, map[string]any{"target": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Collection("admin_delete_requests").Doc("request").Set(ctx, map[string]any{
		"targetUid": "target",
		"status":    "pending",
	}); err != nil {
		t.Fatal(err)
	}
	store, err := NewFirestoreStore(client)
	if err != nil {
		t.Fatal(err)
	}
	for _, granted := range []bool{true, false} {
		err := store.SetExplicitGrant(ctx, "actor", "canChat", "target", granted)
		if err != deletionguard.ErrDeletionInProgress {
			t.Fatalf("grant=%v error=%v, want %v", granted, err, deletionguard.ErrDeletionInProgress)
		}
	}
	document, err := role.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if document.Data()["target"] != true {
		t.Fatalf("role mutation changed a deleting user's grant: %v", document.Data())
	}
}
