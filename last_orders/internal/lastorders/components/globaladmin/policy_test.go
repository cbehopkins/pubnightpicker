package globaladmin

import "testing"

func TestEnsureCanRemoveOnlyTrueGlobalAdministrators(t *testing.T) {
	for _, test := range []struct {
		name   string
		grants map[string]any
		uid    string
		want   error
	}{
		{name: "last true grant is protected", grants: map[string]any{"only": true}, uid: "only", want: ErrLastAdministrator},
		{name: "another true grant remains", grants: map[string]any{"one": true, "two": true}, uid: "one"},
		{name: "false grant is not an administrator", grants: map[string]any{"only": false}, uid: "only"},
		{name: "malformed grant is not an administrator", grants: map[string]any{"only": "true"}, uid: "only"},
		{name: "missing grant is not an administrator", grants: map[string]any{"other": true}, uid: "only"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := EnsureCanRemove(test.grants, test.uid); err != test.want {
				t.Fatalf("error=%v, want %v", err, test.want)
			}
		})
	}
}
