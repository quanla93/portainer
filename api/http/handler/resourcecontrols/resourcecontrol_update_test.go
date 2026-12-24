package resourcecontrols

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

const (
	adminUserID portainer.UserID = 1
	ownerUserID portainer.UserID = 2
	publicRCID                   = portainer.ResourceControlID(1)
	privateRCID                  = portainer.ResourceControlID(2)
)

func TestResourceControlUpdateTransitions(t *testing.T) {
	t.Parallel()

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		err := tx.ResourceControl().Create(&portainer.ResourceControl{
			ID: publicRCID, ResourceID: "public", Type: portainer.ContainerResourceControl, Public: true,
		})
		require.NoError(t, err)

		return tx.ResourceControl().Create(&portainer.ResourceControl{
			ID: privateRCID, ResourceID: "private", Type: portainer.ContainerResourceControl,
			UserAccesses: []portainer.UserResourceAccess{{UserID: ownerUserID, AccessLevel: portainer.ReadWriteAccessLevel}},
		})
	})
	require.NoError(t, err)

	handler := &Handler{DataStore: ds}

	update := func(id portainer.ResourceControlID, isAdmin bool, public bool) int {
		body := `{"Users": [` + strconv.Itoa(int(ownerUserID)) + `]}`
		if public {
			body = `{"Public": true}`
		}

		userID := ownerUserID
		if isAdmin {
			userID = adminUserID
		}

		r := httptest.NewRequest(http.MethodPut, "/resource_controls/"+strconv.Itoa(int(id)), strings.NewReader(body))
		r = mux.SetURLVars(r, map[string]string{"id": strconv.Itoa(int(id))})
		r = r.WithContext(security.StoreRestrictedRequestContext(r, &security.RestrictedRequestContext{
			IsAdmin: isAdmin,
			UserID:  userID,
		}))

		rr := httptest.NewRecorder()
		if err := handler.resourceControlUpdate(rr, r); err != nil {
			return err.StatusCode
		}

		return rr.Code
	}

	isPublic := func(id portainer.ResourceControlID) bool {
		rc, err := ds.ResourceControl().Read(id)
		require.NoError(t, err)

		return rc.Public
	}

	// A non-admin cannot make a public resource control non-public
	require.Equal(t, http.StatusForbidden, update(publicRCID, false, false))
	require.True(t, isPublic(publicRCID))

	// A non-admin can keep a public resource control public
	require.Equal(t, http.StatusOK, update(publicRCID, false, true))
	require.True(t, isPublic(publicRCID))

	// A non-admin can still update a non-public resource control they own
	require.Equal(t, http.StatusOK, update(privateRCID, false, false))
	require.False(t, isPublic(privateRCID))

	// A non-admin can make a non-public resource control public
	require.Equal(t, http.StatusOK, update(privateRCID, false, true))
	require.True(t, isPublic(privateRCID))

	// An admin can make a public resource control non-public
	require.Equal(t, http.StatusOK, update(publicRCID, true, false))
	require.False(t, isPublic(publicRCID))
}

func TestResourceControlUpdateFollowsTheEnvironmentRole(t *testing.T) {
	t.Parallel()

	const (
		readOnlyID portainer.EndpointID = 1
		writableID portainer.EndpointID = 2
		otherID    portainer.EndpointID = 3

		roleTeamID portainer.TeamID = 1
	)

	for _, tc := range []struct {
		name       string
		resourceID string
		rcType     portainer.ResourceControlType
		roles      map[portainer.EndpointID]portainer.RoleID
		teamRoles  map[portainer.EndpointID]portainer.RoleID
		isAdmin    bool
		want       int
	}{
		{name: "container, read-only everywhere", resourceID: "web", rcType: portainer.ContainerResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, otherID: 2}, want: http.StatusForbidden},
		{name: "container, standard on one environment", resourceID: "web", rcType: portainer.ContainerResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, writableID: 3}, want: http.StatusOK},
		{name: "container, role unset", resourceID: "web", rcType: portainer.ContainerResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{writableID: 0}, want: http.StatusOK},
		{name: "container, no environment", resourceID: "web", rcType: portainer.ContainerResourceControl, want: http.StatusOK},
		{name: "stack on the read-only environment", resourceID: "1_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, writableID: 3}, want: http.StatusForbidden},
		{name: "stack on the writable environment", resourceID: "2_my_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, writableID: 3}, want: http.StatusOK},
		{name: "stack without an environment", resourceID: "web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{writableID: 3}, want: http.StatusOK},
		{name: "stack without an environment, read-only everywhere", resourceID: "web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4}, want: http.StatusForbidden},
		{name: "container, team read-only everywhere", resourceID: "web", rcType: portainer.ContainerResourceControl, teamRoles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, otherID: 2}, want: http.StatusForbidden},
		{name: "container, team standard on one environment", resourceID: "web", rcType: portainer.ContainerResourceControl, teamRoles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, writableID: 3}, want: http.StatusOK},
		{name: "stack, team read-only", resourceID: "1_web", rcType: portainer.StackResourceControl, teamRoles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4, writableID: 3}, want: http.StatusForbidden},
		{name: "stack, user standard and team read-only", resourceID: "1_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 3}, teamRoles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4}, want: http.StatusOK},
		{name: "stack on a deleted environment, read-only elsewhere", resourceID: "9_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4}, want: http.StatusForbidden},
		{name: "stack on a deleted environment, standard elsewhere", resourceID: "9_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{writableID: 3}, want: http.StatusOK},
		{name: "administrator with a read-only policy", resourceID: "1_web", rcType: portainer.StackResourceControl, roles: map[portainer.EndpointID]portainer.RoleID{readOnlyID: 4}, isAdmin: true, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, ds := datastore.MustNewTestStore(t, true, false)

			require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
				group := &portainer.EndpointGroup{Name: "group"}
				if err := tx.EndpointGroup().Create(group); err != nil {
					return err
				}

				for _, id := range []portainer.EndpointID{readOnlyID, writableID, otherID} {
					endpoint := &portainer.Endpoint{ID: id, GroupID: group.ID}
					if roleID, ok := tc.roles[id]; ok {
						endpoint.UserAccessPolicies = portainer.UserAccessPolicies{ownerUserID: {RoleID: roleID}}
					}
					if roleID, ok := tc.teamRoles[id]; ok {
						endpoint.TeamAccessPolicies = portainer.TeamAccessPolicies{roleTeamID: {RoleID: roleID}}
					}

					if err := tx.Endpoint().Create(endpoint); err != nil {
						return err
					}
				}

				return tx.ResourceControl().Create(&portainer.ResourceControl{
					ID: privateRCID, ResourceID: tc.resourceID, Type: tc.rcType,
					UserAccesses: []portainer.UserResourceAccess{{UserID: ownerUserID, AccessLevel: portainer.ReadWriteAccessLevel}},
				})
			}))

			resourceControls, err := ds.ResourceControl().ReadAll()
			require.NoError(t, err)
			require.Len(t, resourceControls, 1)

			id := strconv.Itoa(int(resourceControls[0].ID))
			r := httptest.NewRequest(http.MethodPut, "/resource_controls/"+id, strings.NewReader(`{"Public": true}`))
			r = mux.SetURLVars(r, map[string]string{"id": id})
			r = r.WithContext(security.StoreRestrictedRequestContext(r, &security.RestrictedRequestContext{
				IsAdmin: tc.isAdmin, UserID: ownerUserID,
				UserMemberships: []portainer.TeamMembership{{UserID: ownerUserID, TeamID: roleTeamID, Role: portainer.TeamMember}},
			}))

			rr := httptest.NewRecorder()
			code := rr.Code
			if httpErr := (&Handler{DataStore: ds}).resourceControlUpdate(rr, r); httpErr != nil {
				code = httpErr.StatusCode
			}

			require.Equal(t, tc.want, code)
		})
	}
}
