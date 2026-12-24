package authorization

import (
	portainer "github.com/portainer/portainer/api"
)

// The environment roles this edition knows. They are defined in code because the
// roles bucket is empty on installations created with 2.0 or later.
const (
	// RoleIDUnset is stored on policies saved without a role
	RoleIDUnset         portainer.RoleID = 0
	RoleIDEndpointAdmin portainer.RoleID = 1
	RoleIDHelpdesk      portainer.RoleID = 2
	RoleIDStandard      portainer.RoleID = 3
	RoleIDReadOnly      portainer.RoleID = 4
)

const unsupportedRolePriority = 5

// BuiltInRoles returns the roles that can be assigned on an environment.
func BuiltInRoles() []portainer.Role {
	return []portainer.Role{
		{
			ID:          RoleIDEndpointAdmin,
			Name:        "Environment administrator",
			Description: "Currently the same access as a standard user",
			Priority:    1,
		},
		{
			ID:          RoleIDHelpdesk,
			Name:        "Helpdesk",
			Description: "Read-only access of assigned resources in an environment",
			Priority:    2,
		},
		{
			ID:          RoleIDStandard,
			Name:        "Standard user",
			Description: "Full control of assigned resources in an environment",
			Priority:    3,
		},
		{
			ID:          RoleIDReadOnly,
			Name:        "Read-only user",
			Description: "Read-only access of assigned resources in an environment",
			Priority:    4,
		},
	}
}

// ResolveEffectiveAccess resolves the role a user holds on an environment. Unlike a bare
// ResolveUserEndpointAccess call, it never skips a policy whose role is unset or unknown,
// so such a policy cannot fall through to a weaker layer. It returns nil without a policy.
func ResolveEffectiveAccess(userID portainer.UserID, endpoint *portainer.Endpoint, group *portainer.EndpointGroup, memberships []portainer.TeamMembership) *ResolvedAccess {
	roles := append(BuiltInRoles(), portainer.Role{ID: RoleIDUnset, Name: "Standard user (default)", Priority: 3})

	addUnsupported := func(policy portainer.AccessPolicy, ok bool) {
		if ok && FindRoleByID(policy.RoleID, roles) == nil {
			roles = append(roles, portainer.Role{
				ID:       policy.RoleID,
				Name:     "Unsupported role (read-only)",
				Priority: unsupportedRolePriority,
			})
		}
	}

	for _, policies := range []portainer.UserAccessPolicies{endpoint.UserAccessPolicies, group.UserAccessPolicies} {
		policy, ok := policies[userID]
		addUnsupported(policy, ok)
	}

	for _, policies := range []portainer.TeamAccessPolicies{endpoint.TeamAccessPolicies, group.TeamAccessPolicies} {
		for _, membership := range memberships {
			policy, ok := policies[membership.TeamID]
			addUnsupported(policy, ok)
		}
	}

	return ResolveUserEndpointAccess(ResolverInput{
		User:            &portainer.User{ID: userID},
		Endpoint:        endpoint,
		EndpointGroup:   *group,
		UserMemberships: memberships,
		Roles:           roles,
	})
}

// IsRestricted reports whether the access only allows read operations. Every role that is
// not explicitly allowed to write, including an unknown one, is restricted.
func IsRestricted(access *ResolvedAccess) bool {
	return access == nil || access.Role == nil || isRestrictedRole(access.Role.ID)
}

func isRestrictedRole(roleID portainer.RoleID) bool {
	switch roleID {
	case RoleIDUnset, RoleIDEndpointAdmin, RoleIDStandard:
		return false
	}

	return true
}

// CountRestrictedPolicies returns how many environment and group access policies hold a
// role limited to read operations.
func CountRestrictedPolicies(endpoints []portainer.Endpoint, groups []portainer.EndpointGroup) int {
	count := 0

	countPolicies := func(users portainer.UserAccessPolicies, teams portainer.TeamAccessPolicies) {
		for _, policy := range users {
			if isRestrictedRole(policy.RoleID) {
				count++
			}
		}

		for _, policy := range teams {
			if isRestrictedRole(policy.RoleID) {
				count++
			}
		}
	}

	for i := range endpoints {
		countPolicies(endpoints[i].UserAccessPolicies, endpoints[i].TeamAccessPolicies)
	}

	for i := range groups {
		countPolicies(groups[i].UserAccessPolicies, groups[i].TeamAccessPolicies)
	}

	return count
}
