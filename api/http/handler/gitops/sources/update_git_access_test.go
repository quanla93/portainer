package sources

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"

	"github.com/stretchr/testify/require"
)

func TestGitSourceUpdate_RequiresAccessToEveryConsumer(t *testing.T) {
	t.Parallel()

	const (
		ownerID portainer.UserID = iota + 1
		otherID
		adminID
	)

	const (
		initialURL = "https://github.com/org/repo"
		updatedURL = "https://github.com/org/updated"
		urlPayload = `{"url":"` + updatedURL + `"}`
	)

	role := func(id portainer.RoleID) *portainer.RoleID { return &id }

	for _, tc := range []struct {
		name             string
		role             *portainer.RoleID
		stacks           []portainer.Stack
		edgeStack        bool
		template         portainer.UserID
		missingStack     bool
		missingEdgeStack bool
		payload          string
		asAdmin          bool
		want             int
	}{
		{name: "no consumer", want: http.StatusOK},
		{name: "own stack, standard role", role: role(3), stacks: []portainer.Stack{{CreatedBy: "owner"}}, want: http.StatusOK},
		{name: "own stack, role unset", role: role(0), stacks: []portainer.Stack{{CreatedBy: "owner"}}, want: http.StatusOK},
		{name: "own stack, read-only role", role: role(4), stacks: []portainer.Stack{{CreatedBy: "owner"}}, want: http.StatusForbidden},
		{name: "own stack, helpdesk role", role: role(2), stacks: []portainer.Stack{{CreatedBy: "owner"}}, want: http.StatusForbidden},
		{name: "own stack, no environment access", stacks: []portainer.Stack{{CreatedBy: "owner"}}, want: http.StatusForbidden},
		{name: "own stack, environment deleted", role: role(3), stacks: []portainer.Stack{{CreatedBy: "owner", EndpointID: 9}}, want: http.StatusForbidden},
		{name: "stack taken over by the owner", role: role(3), stacks: []portainer.Stack{{CreatedBy: "admin", UpdatedBy: "Owner"}}, want: http.StatusOK},
		{name: "own stack updated by an administrator", role: role(3), stacks: []portainer.Stack{{CreatedBy: "owner", UpdatedBy: "admin"}}, want: http.StatusForbidden},
		{name: "administrator stack", role: role(3), stacks: []portainer.Stack{{CreatedBy: "admin"}}, want: http.StatusForbidden},
		{name: "own stack and administrator stack", role: role(3), stacks: []portainer.Stack{{CreatedBy: "owner"}, {CreatedBy: "admin"}}, want: http.StatusForbidden},
		{name: "stack without a known author", role: role(3), stacks: []portainer.Stack{{CreatedBy: "deleted"}}, want: http.StatusForbidden},
		{name: "edge stack", role: role(3), edgeStack: true, want: http.StatusForbidden},
		{name: "stack being created", role: role(3), missingStack: true, want: http.StatusForbidden},
		{name: "deleted edge stack", role: role(3), missingEdgeStack: true, want: http.StatusOK},
		{name: "own custom template", template: ownerID, want: http.StatusOK},
		{name: "custom template of another user", template: otherID, want: http.StatusForbidden},
		{name: "name only", stacks: []portainer.Stack{{CreatedBy: "admin"}}, payload: `{"name":"renamed"}`, want: http.StatusOK},
		{name: "polling interval only", stacks: []portainer.Stack{{CreatedBy: "admin"}}, payload: `{"interval":"5m"}`, want: http.StatusForbidden},
		{name: "name and credentials", stacks: []portainer.Stack{{CreatedBy: "admin"}}, payload: `{"name":"renamed","authentication":{"username":"u","password":"p"}}`, want: http.StatusForbidden},
		{name: "administrator", stacks: []portainer.Stack{{CreatedBy: "owner"}, {CreatedBy: "admin"}}, edgeStack: true, template: otherID, asAdmin: true, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, store := datastore.MustNewTestStore(t, true, false)

			src := &portainer.Source{Name: "repo", Type: portainer.SourceTypeGit, Git: gitCfg(initialURL)}

			require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
				owner := &portainer.User{ID: ownerID, Username: "owner", Role: portainer.StandardUserRole}
				require.NoError(t, tx.User().Create(owner))
				require.NoError(t, tx.User().Create(&portainer.User{ID: otherID, Username: "other", Role: portainer.StandardUserRole}))
				require.NoError(t, tx.User().Create(&portainer.User{ID: adminID, Username: "admin", Role: portainer.AdministratorRole}))

				group := &portainer.EndpointGroup{Name: "group"}
				require.NoError(t, tx.EndpointGroup().Create(group))

				endpoint := &portainer.Endpoint{ID: 1, GroupID: group.ID}
				if tc.role != nil {
					endpoint.UserAccessPolicies = portainer.UserAccessPolicies{ownerID: {RoleID: *tc.role}}
				}
				require.NoError(t, tx.Endpoint().Create(endpoint))

				require.NoError(t, tx.Source().Create(source.NewUserContext(owner, nil), src))
				files := []portainer.ArtifactFile{{SourceID: src.ID}}

				wf := &portainer.Workflow{}
				for i, stack := range tc.stacks {
					stack.ID = portainer.StackID(i + 1)
					if stack.EndpointID == 0 {
						stack.EndpointID = endpoint.ID
					}
					require.NoError(t, tx.Stack().Create(&stack))

					wf.Artifacts = append(wf.Artifacts, portainer.Artifact{StackID: stack.ID, Files: files})
				}

				if tc.edgeStack {
					require.NoError(t, tx.EdgeStack().Create(1, &portainer.EdgeStack{ID: 1}))
					wf.Artifacts = append(wf.Artifacts, portainer.Artifact{EdgeStackID: 1, Files: files})
				}

				if tc.missingStack {
					wf.Artifacts = append(wf.Artifacts, portainer.Artifact{StackID: 50, Files: files})
				}

				if tc.missingEdgeStack {
					wf.Artifacts = append(wf.Artifacts, portainer.Artifact{EdgeStackID: 50, Files: files})
				}

				require.NoError(t, tx.Workflow().Create(wf))

				if tc.template != 0 {
					require.NoError(t, tx.CustomTemplate().Create(&portainer.CustomTemplate{ID: 1, CreatedByUserID: tc.template, Artifact: &portainer.Artifact{Files: files}}))
				}

				return nil
			}))

			payload := tc.payload
			if payload == "" {
				payload = urlPayload
			}

			req := httptest.NewRequest(http.MethodPut, "/gitops/sources/"+strconv.Itoa(int(src.ID)), strings.NewReader(payload))
			if tc.asAdmin {
				req = withRoleSecurityContext(req, adminID, portainer.AdministratorRole)
			} else {
				req = withRoleSecurityContext(req, ownerID, portainer.StandardUserRole)
			}

			rr := httptest.NewRecorder()
			newTestHandler(t, store).ServeHTTP(rr, req)
			require.Equal(t, tc.want, rr.Code, rr.Body.String())

			stored, err := store.Source().Read(adminUserContext, src.ID)
			require.NoError(t, err)

			if tc.want == http.StatusOK && payload == urlPayload {
				require.Equal(t, updatedURL, stored.Git.URL)
			} else {
				require.Equal(t, initialURL, stored.Git.URL)
				require.Nil(t, stored.Git.Authentication)
				require.Empty(t, stored.Interval)
			}
		})
	}
}
