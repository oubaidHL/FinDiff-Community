// SPDX-License-Identifier: AGPL-3.0-only

package auth

import "testing"

func TestRoleAtLeast(t *testing.T) {
	cases := []struct {
		have, need string
		want       bool
	}{
		{RoleAdmin, RoleAdmin, true},
		{RoleAdmin, RoleEditor, true},
		{RoleAdmin, RoleViewer, true},
		{RoleEditor, RoleAdmin, false},
		{RoleEditor, RoleEditor, true},
		{RoleEditor, RoleViewer, true},
		{RoleViewer, RoleEditor, false},
		{RoleViewer, RoleViewer, true},
		{"", RoleViewer, false},
		{"root", RoleViewer, false},
	}
	for _, c := range cases {
		if got := RoleAtLeast(c.have, c.need); got != c.want {
			t.Errorf("RoleAtLeast(%q,%q) = %v, want %v", c.have, c.need, got, c.want)
		}
	}
}

func TestValidRole(t *testing.T) {
	for _, r := range []string{RoleViewer, RoleEditor, RoleAdmin} {
		if !ValidRole(r) {
			t.Errorf("%q should be valid", r)
		}
	}
	for _, r := range []string{"", "root", "Admin"} {
		if ValidRole(r) {
			t.Errorf("%q should be invalid", r)
		}
	}
}
