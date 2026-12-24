package stacks

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/stretchr/testify/require"
)

func TestStackGitUpdate_SourceSharedWithAnotherUser(t *testing.T) {
	t.Parallel()

	const (
		stackID      portainer.StackID = 1
		otherStackID portainer.StackID = 2
	)

	for _, tc := range []struct {
		name, method, target string
		shared               bool
		want                 int
	}{
		{name: "git settings, own source", method: http.MethodPost, target: "/stacks/1/git?endpointId=1", want: http.StatusOK},
		{name: "git settings, shared source", method: http.MethodPost, target: "/stacks/1/git?endpointId=1", shared: true, want: http.StatusForbidden},
		{name: "kubernetes stack, own source", method: http.MethodPut, target: "/stacks/1?endpointId=1", want: http.StatusOK},
		{name: "kubernetes stack, shared source", method: http.MethodPut, target: "/stacks/1?endpointId=1", shared: true, want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, store := datastore.MustNewTestStore(t, true, false)

			user := &portainer.User{Username: "user", Role: portainer.StandardUserRole}
			src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{
				URL:            "https://github.com/org/repo",
				Authentication: &gittypes.GitAuthentication{Username: "user", Password: "secret"},
			}}

			require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
				require.NoError(t, tx.User().Create(user))
				require.NoError(t, tx.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))

				group := &portainer.EndpointGroup{Name: "group"}
				require.NoError(t, tx.EndpointGroup().Create(group))
				require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
					ID: 1, GroupID: group.ID, Type: portainer.KubernetesLocalEnvironment,
					UserAccessPolicies: portainer.UserAccessPolicies{user.ID: {RoleID: 3}},
					SecuritySettings:   portainer.EndpointSecuritySettings{AllowStackManagementForRegularUsers: true},
				}))

				require.NoError(t, tx.Source().Create(source.NewUserContext(user, nil), src))

				stackIDs := []portainer.StackID{stackID}
				if tc.shared {
					stackIDs = append(stackIDs, otherStackID)
				}

				for _, id := range stackIDs {
					wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: id, Files: []portainer.ArtifactFile{{SourceID: src.ID}}}}}
					require.NoError(t, tx.Workflow().Create(wf))
					require.NoError(t, tx.Stack().Create(&portainer.Stack{ID: id, EndpointID: 1, Type: portainer.KubernetesStack, CreatedBy: "admin", WorkflowID: wf.ID}))
				}

				return nil
			}))

			handler := NewHandler(testhelpers.NewTestRequestBouncer(), nil)
			handler.DataStore = store

			// Without authentication in the payload, the credentials of the source are removed
			req := httptest.NewRequest(tc.method, tc.target, strings.NewReader("{}"))
			req = req.WithContext(security.StoreRestrictedRequestContext(req, &security.RestrictedRequestContext{UserID: user.ID, User: user}))

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			require.Equal(t, tc.want, rr.Code, rr.Body.String())

			stored, err := store.Source().Read(source.InsecureNewAdminContext(), src.ID)
			require.NoError(t, err)
			require.Equal(t, tc.shared, stored.Git.Authentication != nil)

			stack, err := store.Stack().Read(stackID)
			require.NoError(t, err)
			require.Equal(t, !tc.shared, stack.UpdatedBy == user.Username)
		})
	}
}
