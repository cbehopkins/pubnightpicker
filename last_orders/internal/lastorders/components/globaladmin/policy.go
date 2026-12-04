package globaladmin

import "errors"

// ErrLastAdministrator identifies an operation that would leave no global administrator.
var ErrLastAdministrator = errors.New("cannot remove the last global administrator")

// HasGrant reports whether uid has an explicit true global-administrator grant.
func HasGrant(grants map[string]any, uid string) bool {
	return uid != "" && grants[uid] == true
}

// EnsureCanRemove rejects removal of uid when it is the only true grant.
func EnsureCanRemove(grants map[string]any, uid string) error {
	if !HasGrant(grants, uid) {
		return nil
	}
	count := 0
	for _, value := range grants {
		if value == true {
			count++
		}
	}
	if count <= 1 {
		return ErrLastAdministrator
	}
	return nil
}
