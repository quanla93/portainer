package authorization

import (
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/require"
)

func TestResolveEffectiveAccess(t *testing.T) {
	t.Parallel()

	const (
		userID portainer.UserID = 7
		teamA  portainer.TeamID = 1
		teamB  portainer.TeamID = 2
	)

	user := func(roleID portainer.RoleID) portainer.UserAccessPolicies {
		return portainer.UserAccessPolicies{userID: {RoleID: roleID}}
	}

	teams := func(roleA, roleB portainer.RoleID) portainer.TeamAccessPolicies {
		return portainer.TeamAccessPolicies{teamA: {RoleID: roleA}, teamB: {RoleID: roleB}}
	}

	for _, tc := range []struct {
		name           string
		endpoint       portainer.Endpoint
		group          portainer.EndpointGroup
		wantRole       portainer.RoleID
		wantRestricted bool
	}{
		{name: "user standard beats team read-only", endpoint: portainer.Endpoint{UserAccessPolicies: user(3), TeamAccessPolicies: teams(4, 4)}, wantRole: 3},
		{name: "teams standard and read-only", endpoint: portainer.Endpoint{TeamAccessPolicies: teams(3, 4)}, wantRole: 4, wantRestricted: true},
		{name: "teams helpdesk and standard", endpoint: portainer.Endpoint{TeamAccessPolicies: teams(2, 3)}, wantRole: 3},
		{name: "teams read-only and unknown", endpoint: portainer.Endpoint{TeamAccessPolicies: teams(4, 99)}, wantRole: 99, wantRestricted: true},
		{name: "teams unset and read-only", endpoint: portainer.Endpoint{TeamAccessPolicies: teams(0, 4)}, wantRole: 4, wantRestricted: true},
		{name: "unset on the environment beats read-only on the group", endpoint: portainer.Endpoint{UserAccessPolicies: user(0)}, group: portainer.EndpointGroup{UserAccessPolicies: user(4)}, wantRole: 0},
		{name: "unknown on the environment does not fall through to the group", endpoint: portainer.Endpoint{UserAccessPolicies: user(99)}, group: portainer.EndpointGroup{UserAccessPolicies: user(3)}, wantRole: 99, wantRestricted: true},
		{name: "group user policy beats team policy", endpoint: portainer.Endpoint{TeamAccessPolicies: teams(3, 3)}, group: portainer.EndpointGroup{UserAccessPolicies: user(4)}, wantRole: 4, wantRestricted: true},
		{name: "group team policy", group: portainer.EndpointGroup{TeamAccessPolicies: teams(5, 3)}, wantRole: 5, wantRestricted: true},
		{name: "environment administrator", endpoint: portainer.Endpoint{UserAccessPolicies: user(1)}, wantRole: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			access := ResolveEffectiveAccess(userID, &tc.endpoint, &tc.group, []portainer.TeamMembership{{UserID: userID, TeamID: teamA}, {UserID: userID, TeamID: teamB}})
			require.NotNil(t, access)
			require.Equal(t, tc.wantRole, access.Role.ID)
			require.Equal(t, tc.wantRestricted, IsRestricted(access))
		})
	}

	// A user without any policy has no role, and no role is not a right to write
	access := ResolveEffectiveAccess(userID, &portainer.Endpoint{}, &portainer.EndpointGroup{}, nil)
	require.Nil(t, access)
	require.True(t, IsRestricted(access))
}

func TestCountRestrictedPolicies(t *testing.T) {
	t.Parallel()

	endpoints := []portainer.Endpoint{{
		UserAccessPolicies: portainer.UserAccessPolicies{1: {RoleID: 0}, 2: {RoleID: 4}, 3: {RoleID: 3}},
		TeamAccessPolicies: portainer.TeamAccessPolicies{1: {RoleID: 1}, 2: {RoleID: 99}},
	}}
	groups := []portainer.EndpointGroup{{
		UserAccessPolicies: portainer.UserAccessPolicies{1: {RoleID: 2}},
		TeamAccessPolicies: portainer.TeamAccessPolicies{1: {RoleID: 3}},
	}}

	require.Equal(t, 3, CountRestrictedPolicies(endpoints, groups))
	require.Zero(t, CountRestrictedPolicies(nil, nil))
}
