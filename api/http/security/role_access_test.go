package security

import (
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	httperrors "github.com/portainer/portainer/api/http/errors"
	"github.com/portainer/portainer/api/jwt"
	"github.com/portainer/portainer/pkg/authorization"

	"github.com/stretchr/testify/require"
)

const (
	roleTestUserID     portainer.UserID     = 7
	roleTestAdminID    portainer.UserID     = 8
	roleTestEndpointID portainer.EndpointID = 1
)

func setupRoleBouncer(t *testing.T, populateRoles bool) (*RequestBouncer, dataservices.DataStore) {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, true, true)

	if populateRoles {
		for _, role := range authorization.BuiltInRoles() {
			require.NoError(t, store.Role().Create(&role))
		}
	}

	jwtService, err := jwt.NewService("1h", store)
	require.NoError(t, err)

	return NewRequestBouncer(t.Context(), store, jwtService, apikey.NewAPIKeyService(nil, nil)), store
}

func authorizeAs(t *testing.T, bouncer *RequestBouncer, r *http.Request, userRole portainer.UserRole, endpoint *portainer.Endpoint) error {
	t.Helper()

	userID := roleTestUserID
	if userRole == portainer.AdministratorRole {
		userID = roleTestAdminID
	}

	r = r.WithContext(StoreTokenData(r, &portainer.TokenData{ID: userID, Role: userRole}))

	return bouncer.AuthorizedEndpointOperation(r, endpoint)
}

func TestAuthorizedEndpointOperation_RoleMatrix(t *testing.T) {
	t.Parallel()

	bouncer, _ := setupRoleBouncer(t, false)

	const kube = "/1/kubernetes/api/v1/namespaces/default"

	requests := []struct {
		method string
		path   string
		header string
		read   bool
	}{
		// Docker
		{method: "GET", path: "/1/docker/containers/json", read: true},
		{method: "GET", path: "/1/docker/containers/json/", read: true},
		{method: "GET", path: "/1/docker/v1.47/containers/web/json", read: true},
		{method: "GET", path: "/1/docker/containers/web/logs", read: true},
		{method: "GET", path: "/1/docker/containers/export/json", read: true},
		{method: "GET", path: "/1/docker/images/library/nginx:latest/json", read: true},
		{method: "HEAD", path: "/1/docker/containers/web/archive", read: true},
		{method: "OPTIONS", path: "/1/docker/containers/json", read: true},
		{method: "POST", path: "/1/docker/containers/create"},
		{method: "POST", path: "/1/docker/v1.47/containers/web/start"},
		{method: "POST", path: "/1/docker/containers/web/exec"},
		{method: "POST", path: "/1/docker/containers/web/wait"},
		{method: "POST", path: "/1/docker/auth"},
		{method: "PUT", path: "/1/docker/containers/web/archive"},
		{method: "DELETE", path: "/1/docker/containers/web"},
		{method: "DELETE", path: "/1/docker/v1.47/containers/web"},
		{method: "GET", path: "/1/docker/containers/web/export"},
		{method: "GET", path: "/1/docker/containers/web/export/"},
		{method: "GET", path: "/1/docker/v1.47/containers/web/export"},
		{method: "GET", path: "/1/docker/containers/web/archive"},
		{method: "GET", path: "/1/docker/containers/web/attach/ws"},
		{method: "GET", path: "/1/docker/libpod/containers/web/export"},
		{method: "GET", path: "/1/docker/containers/app/web/export"},
		{method: "GET", path: "/1/agent/docker/containers/web/archive"},
		// The route prefix can absorb the slash before the Docker path
		{method: "GET", path: "/1/dockercontainers/docker/export"},

		// Kubernetes
		{method: "GET", path: kube + "/pods", read: true},
		{method: "GET", path: kube + "/pods/web/log", read: true},
		{method: "POST", path: kube + "/pods"},
		{method: "PUT", path: kube + "/pods/web"},
		{method: "PATCH", path: kube + "/pods/web"},
		{method: "DELETE", path: kube + "/pods/web"},
		{method: "GET", path: kube + "/pods/web/exec"},
		{method: "GET", path: kube + "/pods/web/attach"},
		{method: "GET", path: kube + "/pods/web/portforward"},
		{method: "GET", path: kube + "/pods/web/proxy/"},
		{method: "HEAD", path: kube + "/services/http:web:80/proxy/index.html"},
		{method: "GET", path: "/1/kubernetes/api/v1/nodes/node-1/proxy/logs"},
		{method: "GET", path: "/1/docker/api/v1/namespaces/default/pods/web/exec"},
		{method: "GET", path: "/1/kubernetesapi/v1/namespaces/default/pods/web/exec"},
		{method: "POST", path: "/1/kubernetes/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", read: true},
		{method: "POST", path: "/1/kubernetes/apis/authorization.k8s.io/v1/selfsubjectrulesreviews", read: true},
		{method: "POST", path: "/1/kubernetes/apis/authentication.k8s.io/v1/selfsubjectreviews", read: true},
		{method: "DELETE", path: "/1/kubernetes/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"},
		{method: "POST", path: "/1/docker/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"},
		{method: "POST", path: "/1/docker/1/kubernetes/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"},
		{method: "POST", path: "/1/kubernetes/apis/authorization.k8s.io/v1/selfsubjectaccessreviews/x"},
		{method: "POST", path: "/1/kubernetes/apis/authorization.k8s.io/v1/subjectaccessreviews"},
		{method: "POST", path: "/1/kubernetes/apis/authentication.k8s.io/v1/tokenreviews"},
		{method: "POST", path: kube + "/serviceaccounts/default/token"},

		// Other environment operations
		{method: "GET", path: "/1/azure/subscriptions", read: true},
		{method: "PUT", path: "/1/azure/subscriptions/1/resourceGroups/a"},
		{method: "DELETE", path: "/1/azure/subscriptions/1/resourceGroups/a"},
		{method: "GET", path: "/1/docker/v2/browse/ls", read: true},
		{method: "DELETE", path: "/1/docker/v2/browse/delete"},
		{method: "GET", path: "/1/docker/v1/browse/data/ls", read: true},
		{method: "GET", path: "/1/docker/volumes/browse", read: true},
		{method: "GET", path: "/1/docker/browse/get"},
		{method: "GET", path: "/1/docker/v2/browse/get"},
		{method: "GET", path: "/1/docker/v2/browse/get/"},
		{method: "GET", path: "/1/docker/v1/browse/data/get"},
		{method: "GET", path: "/1/docker/v1/browse/app/data/get"},
		{method: "GET", path: "/1/docker/v2/Browse/GET"},
		{method: "GET", path: "/1/dockerbrowse/get"},
		{method: "GET", path: "/1/agent/docker/v2/browse/get"},
		{method: "GET", path: "/1/agent/kubernetes/v2/browse/get"},
		{method: "GET", path: "/1/agent/host/info", read: true},
		{method: "GET", path: "/1/kubernetes/helm", read: true},
		{method: "POST", path: "/1/kubernetes/helm"},
		{method: "POST", path: "/1/kubernetes/helm/web/rollback"},
		{method: "DELETE", path: "/1/kubernetes/helm/web"},
		{method: "GET", path: "/stacks/1", read: true},
		{method: "GET", path: "/stacks/1/file", read: true},
		{method: "PUT", path: "/stacks/1"},
		{method: "POST", path: "/stacks/1/git"},
		{method: "PUT", path: "/stacks/1/git/redeploy"},
		{method: "POST", path: "/stacks/1/start"},
		{method: "POST", path: "/stacks/1/stop"},
		{method: "POST", path: "/stacks/1/migrate"},
		{method: "DELETE", path: "/stacks/1"},
		{method: "POST", path: "/stacks/create/standalone/string"},
		{method: "GET", path: "/websocket/exec"},
		{method: "GET", path: "/websocket/attach"},
		{method: "GET", path: "/websocket/pod"},
		{method: "GET", path: "/websocket/kubernetes-shell"},
		{method: "POST", path: "/docker/1/containers/web/recreate"},
		{method: "PUT", path: "/endpoints/1/forceupdateservice"},
		{method: "POST", path: "/kubernetes/1/jobs/delete"},

		// Methods nobody classified
		{method: "get", path: "/1/docker/containers/json"},
		{method: "TRACE", path: "/1/docker/containers/json"},
		{method: "CONNECT", path: "/1/docker/containers/json"},

		// Paths the environment could read differently than Portainer
		{method: "GET", path: "/1/docker/info/../containers/web/export"},
		{method: "GET", path: "/1/docker/info/%2e%2e/containers/web/export"},
		{method: "GET", path: "/1/docker/./containers/json"},
		{method: "GET", path: "/1/docker//containers/web/export"},
		{method: "GET", path: "/1/docker/containers/web//export"},
		{method: "GET", path: "/1/docker/containers/web/export//"},
		{method: "GET", path: "/1/docker/containers/web%2Fexport"},
		{method: "GET", path: "/1/docker/containers/web%2fexport"},
		{method: "GET", path: "/1/docker/containers/web%252Fexport"},
		{method: "GET", path: "/1/docker/containers/web/%65xport"},
		{method: "GET", path: "/1/docker/containers/web%5Cexport"},
		{method: "GET", path: "/1/docker/Containers/web/EXPORT"},
		{method: "GET", path: kube + "/pods/web%2Fexec"},
		{method: "GET", path: kube + "/pods/web%252Fexec"},
		{method: "GET", path: kube + "/pods/web/e%78ec"},
		{method: "GET", path: kube + "/pods/web/Exec"},
		{method: "GET", path: kube + "/pods/x/../web/exec"},
		{method: "GET", path: "/1/kubernetes/api/%76%31/namespaces/default/services/web/proxy/"},
		{method: "GET", path: "/websocket%2Fexec"},
		{method: "GET", path: "/%77ebsocket/exec"},
		{method: "GET", path: "//websocket/exec"},
		{method: "GET", path: "/1/docker/containers/web/export;x=1"},
		{method: "GET", path: "/1/docker/containers/web/export%3Bx=1"},
		{method: "GET", path: "/1/docker/containers/web/export%00"},
		{method: "GET", path: "/1/docker/containers/web/export%0A"},
		{method: "GET", path: "/1/docker/containers/web/export%09"},
		{method: "GET", path: "/1/docker/containers/a%0Ab/export"},
		{method: "GET", path: "/1/docker/containers/web/export%7F"},
		{method: "GET", path: "/1/docker/containers/web/export%C2%85"},

		// Headers that change what the request does
		{method: "GET", path: "/1/kubernetes/api/v1/pods", header: "Upgrade"},
		{method: "GET", path: "/1/azure/subscriptions", header: "X-HTTP-Method-Override"},
		{method: "GET", path: "/1/azure/subscriptions", header: "X-HTTP-Method"},
		{method: "GET", path: "/1/azure/subscriptions", header: "X-Method-Override"},
		{method: "GET", path: "/1/azure/subscriptions", header: "X_HTTP_Method_Override"},
	}

	for _, roleID := range []portainer.RoleID{0, 1, 2, 3, 4, 5, 99} {
		restricted := roleID != 0 && roleID != 1 && roleID != 3

		endpoint := &portainer.Endpoint{
			ID:                 roleTestEndpointID,
			GroupID:            1,
			UserAccessPolicies: portainer.UserAccessPolicies{roleTestUserID: {RoleID: roleID}, roleTestAdminID: {RoleID: roleID}},
		}

		for _, tc := range requests {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.header != "" {
				r.Header.Set(tc.header, "DELETE")
			}

			err := authorizeAs(t, bouncer, r, portainer.StandardUserRole, endpoint)
			if restricted && !tc.read {
				require.ErrorIs(t, err, ErrRoleReadOnly, "role %d: %s %s %s", roleID, tc.method, tc.path, tc.header)
			} else {
				require.NoError(t, err, "role %d: %s %s %s", roleID, tc.method, tc.path, tc.header)
			}

			require.NoError(t, authorizeAs(t, bouncer, r, portainer.AdministratorRole, endpoint), "administrator with role %d: %s %s", roleID, tc.method, tc.path)
		}
	}
}

func TestAuthorizedEndpointOperation_RoleResolution(t *testing.T) {
	t.Parallel()

	const (
		teamA portainer.TeamID = 1
		teamB portainer.TeamID = 2
	)

	user := func(roleID portainer.RoleID) portainer.UserAccessPolicies {
		return portainer.UserAccessPolicies{roleTestUserID: {RoleID: roleID}}
	}

	for _, populateRoles := range []bool{false, true} {
		bouncer, store := setupRoleBouncer(t, populateRoles)

		require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
			for _, teamID := range []portainer.TeamID{teamA, teamB} {
				if err := tx.TeamMembership().Create(&portainer.TeamMembership{UserID: roleTestUserID, TeamID: teamID, Role: portainer.TeamMember}); err != nil {
					return err
				}
			}

			return nil
		}))

		for _, tc := range []struct {
			name          string
			endpointUsers portainer.UserAccessPolicies
			endpointTeams portainer.TeamAccessPolicies
			groupUsers    portainer.UserAccessPolicies
			groupTeams    portainer.TeamAccessPolicies
			wantErr       error
		}{
			{name: "user standard, team read-only", endpointUsers: user(3), endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 4}}},
			{name: "teams standard and read-only", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 3}, teamB: {RoleID: 4}}, wantErr: ErrRoleReadOnly},
			{name: "teams helpdesk and standard", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 2}, teamB: {RoleID: 3}}},
			{name: "unset on environment, read-only on group", endpointUsers: user(0), groupUsers: user(4)},
			{name: "unknown on environment, standard on group", endpointUsers: user(99), groupUsers: user(3), wantErr: ErrRoleReadOnly},
			{name: "read-only on group", groupUsers: user(4), wantErr: ErrRoleReadOnly},
			{name: "teams helpdesk and read-only", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 2}, teamB: {RoleID: 4}}, wantErr: ErrRoleReadOnly},
			{name: "teams environment administrator and read-only", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 4}, teamB: {RoleID: 1}}, wantErr: ErrRoleReadOnly},
			{name: "teams standard and unknown", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 3}, teamB: {RoleID: 99}}, wantErr: ErrRoleReadOnly},
			{name: "standard team on group", groupTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 3}}},
			{name: "read-only team on group", groupTeams: portainer.TeamAccessPolicies{teamB: {RoleID: 4}}, wantErr: ErrRoleReadOnly},
			{name: "teams standard and read-only on group", groupTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 3}, teamB: {RoleID: 4}}, wantErr: ErrRoleReadOnly},
			{name: "read-only team on environment, standard team on group", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 4}}, groupTeams: portainer.TeamAccessPolicies{teamB: {RoleID: 3}}, wantErr: ErrRoleReadOnly},
			{name: "standard team on environment, read-only team on group", endpointTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 3}}, groupTeams: portainer.TeamAccessPolicies{teamB: {RoleID: 4}}},
			{name: "standard user on group, read-only team on group", groupUsers: user(3), groupTeams: portainer.TeamAccessPolicies{teamA: {RoleID: 4}}},
			{name: "no policy", wantErr: httperrors.ErrEndpointAccessDenied},
		} {
			group := &portainer.EndpointGroup{Name: tc.name, UserAccessPolicies: tc.groupUsers, TeamAccessPolicies: tc.groupTeams}
			require.NoError(t, store.EndpointGroup().Create(group))

			endpoint := &portainer.Endpoint{ID: roleTestEndpointID, GroupID: group.ID, UserAccessPolicies: tc.endpointUsers, TeamAccessPolicies: tc.endpointTeams}

			r := httptest.NewRequest(http.MethodPost, "/1/docker/containers/create", nil)
			require.ErrorIs(t, authorizeAs(t, bouncer, r, portainer.StandardUserRole, endpoint), tc.wantErr, "%s, roles in the database: %t", tc.name, populateRoles)
			require.NoError(t, authorizeAs(t, bouncer, r, portainer.AdministratorRole, endpoint))
		}
	}
}
