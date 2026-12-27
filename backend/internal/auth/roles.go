// SPDX-License-Identifier: AGPL-3.0-only

package auth

// Roles, lowest to highest privilege. A role grants everything the roles
// below it grant.
const (
	RoleViewer = "viewer" // read stored history; use the AI Copilot
	RoleEditor = "editor" // viewer + change configuration and run checks/scans against monitored databases
	RoleAdmin  = "admin"  // editor + manage users, monitored databases and settings
)

var roleRank = map[string]int{RoleViewer: 1, RoleEditor: 2, RoleAdmin: 3}

// ValidRole reports whether r is one of the known roles.
func ValidRole(r string) bool { _, ok := roleRank[r]; return ok }

// RoleAtLeast reports whether have grants at least the privileges of need.
// An unknown or empty role grants nothing.
func RoleAtLeast(have, need string) bool {
	h, ok := roleRank[have]
	if !ok {
		return false
	}
	return h >= roleRank[need]
}
