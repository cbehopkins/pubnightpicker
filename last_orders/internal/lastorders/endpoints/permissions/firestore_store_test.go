package permissions

import "testing"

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
	for _, permission := range []string{"admin", "canChat", "canVote", "groupScopedPermission", "futurePermission"} {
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
