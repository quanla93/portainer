package deployments

import (
	"os"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/stretchr/testify/require"
)

func TestRedeployFollowsTheRoleOfTheAuthor(t *testing.T) {
	t.Parallel()

	const teamID portainer.TeamID = 1

	policy := func(roleID portainer.RoleID) portainer.AccessPolicy { return portainer.AccessPolicy{RoleID: roleID} }
	user := func(roleID portainer.RoleID) func(portainer.UserID, *portainer.Endpoint, *portainer.EndpointGroup) {
		return func(userID portainer.UserID, endpoint *portainer.Endpoint, _ *portainer.EndpointGroup) {
			endpoint.UserAccessPolicies = portainer.UserAccessPolicies{userID: policy(roleID)}
		}
	}

	for i, tc := range []struct {
		name     string
		userRole portainer.UserRole
		access   func(portainer.UserID, *portainer.Endpoint, *portainer.EndpointGroup)
		deployed bool
	}{
		{name: "helpdesk", userRole: portainer.StandardUserRole, access: user(2)},
		{name: "read-only", userRole: portainer.StandardUserRole, access: user(4)},
		{name: "unknown role", userRole: portainer.StandardUserRole, access: user(99)},
		{name: "read-only team on the group", userRole: portainer.StandardUserRole, access: func(_ portainer.UserID, _ *portainer.Endpoint, group *portainer.EndpointGroup) {
			group.TeamAccessPolicies = portainer.TeamAccessPolicies{teamID: policy(4)}
		}},
		{name: "role unset", userRole: portainer.StandardUserRole, access: user(0), deployed: true},
		{name: "environment administrator", userRole: portainer.StandardUserRole, access: user(1), deployed: true},
		{name: "standard", userRole: portainer.StandardUserRole, access: user(3), deployed: true},
		{name: "no policy", userRole: portainer.StandardUserRole, deployed: true},
		{name: "administrator with a read-only policy", userRole: portainer.AdministratorRole, access: user(4), deployed: true},
	} {
		for j, webhook := range []string{"", "3f4d3f0a-6f0e-4c39-b0a6-0f5a3a5c6b1e"} {
			// Polls of the same stack ID share their result across the whole package
			stackID := portainer.StackID(100 + 2*i + j)

			trigger := "polling"
			if webhook != "" {
				trigger = "webhook"
			}

			t.Run(tc.name+"/"+trigger, func(t *testing.T) {
				t.Parallel()

				_, store := datastore.MustNewTestStore(t, true, false)

				fileService, err := filesystem.NewService(t.TempDir(), "")
				require.NoError(t, err)

				author := &portainer.User{Username: "author", Role: tc.userRole}
				require.NoError(t, store.User().Create(author))
				require.NoError(t, store.TeamMembership().Create(&portainer.TeamMembership{UserID: author.ID, TeamID: teamID, Role: portainer.TeamMember}))

				group := &portainer.EndpointGroup{Name: "group"}
				endpoint := &portainer.Endpoint{ID: 1}
				if tc.access != nil {
					tc.access(author.ID, endpoint, group)
				}

				require.NoError(t, store.EndpointGroup().Create(group))
				endpoint.GroupID = group.ID
				require.NoError(t, store.Endpoint().Create(endpoint))

				src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "url"}}
				require.NoError(t, store.Source().Create(source.NewUserContext(author, nil), src))

				wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: stackID, Files: []portainer.ArtifactFile{{SourceID: src.ID}}}}}
				require.NoError(t, store.Workflow().Create(wf))

				projectPath := t.TempDir()
				require.NoError(t, os.WriteFile(filesystem.JoinPaths(projectPath, "docker-compose.yml"), []byte("services:\n  web:\n    image: alpine\n    network_mode: none\n"), 0o600))

				require.NoError(t, store.Stack().Create(&portainer.Stack{
					ID:          stackID,
					EndpointID:  endpoint.ID,
					ProjectPath: projectPath,
					EntryPoint:  "docker-compose.yml",
					CreatedBy:   author.Username,
					WorkflowID:  wf.ID,
					Type:        portainer.DockerComposeStack,
					Status:      portainer.StackStatusActive,
					AutoUpdate:  &portainer.AutoUpdateSettings{Webhook: webhook},
				}))

				before, err := store.Stack().Read(stackID)
				require.NoError(t, err)

				deployer := &recordingDeployer{}
				redeploy := RedeployWhenChanged
				if webhook != "" {
					redeploy = RedeployWhenChangedFromWebhook
				}

				require.NoError(t, redeploy(t.Context(), stackID, deployer, store, testhelpers.NewGitService(nil, "newHash"), fileService))

				if tc.deployed {
					// A webhook deploys in the background; wait for its last write
					require.Eventually(t, func() bool {
						stack, err := store.Stack().Read(stackID)

						return err == nil && deployer.composeDeployed.Load() && stack.Status == portainer.StackStatusActive && len(stack.DeploymentStatus) > 1
					}, 10*time.Second, 10*time.Millisecond)

					return
				}

				if webhook != "" {
					require.Never(t, deployer.composeDeployed.Load, 500*time.Millisecond, 20*time.Millisecond)
				}
				require.False(t, deployer.composeDeployed.Load())

				after, err := store.Stack().Read(stackID)
				require.NoError(t, err)
				require.Equal(t, before, after, "a skipped update must leave the stack untouched")
			})
		}
	}
}
