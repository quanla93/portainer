package workflows

import (
	"errors"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/stretchr/testify/require"
)

type failingStackService struct {
	dataservices.StackService
	err error
}

func (s failingStackService) Read(portainer.StackID) (*portainer.Stack, error) { return nil, s.err }

type failingStackTx struct {
	dataservices.DataStoreTx
	err error
}

func (tx failingStackTx) Stack() dataservices.StackService {
	return failingStackService{StackService: tx.DataStoreTx.Stack(), err: tx.err}
}

func TestSourceUpdateAccess(t *testing.T) {
	t.Parallel()

	const (
		ownStackID    portainer.StackID = 1
		otherStackID  portainer.StackID = 2
		teamID        portainer.TeamID  = 1
		newCredential                   = "new"
	)

	_, store := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		owner := &portainer.User{Username: "owner", Role: portainer.StandardUserRole}
		require.NoError(t, tx.User().Create(owner))
		require.NoError(t, tx.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))

		group := &portainer.EndpointGroup{Name: "group", TeamAccessPolicies: portainer.TeamAccessPolicies{teamID: {RoleID: 3}}}
		require.NoError(t, tx.EndpointGroup().Create(group))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{ID: 1, GroupID: group.ID}))

		// The administrator is still the recorded author of the stack that the owner is changing
		require.NoError(t, tx.Stack().Create(&portainer.Stack{ID: ownStackID, EndpointID: 1, CreatedBy: "admin"}))
		require.NoError(t, tx.Stack().Create(&portainer.Stack{ID: otherStackID, EndpointID: 1, CreatedBy: "admin"}))

		userContext := source.NewUserContext(owner, []portainer.TeamMembership{{UserID: owner.ID, TeamID: teamID}})

		src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "https://github.com/org/repo"}}
		require.NoError(t, tx.Source().Create(userContext, src))

		files := func() []portainer.ArtifactFile { return []portainer.ArtifactFile{{SourceID: src.ID}} }

		wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: ownStackID, Files: files()}}}
		require.NoError(t, tx.Workflow().Create(wf))

		save := func(password string) error {
			return SaveWorkflowGitConfig(tx, userContext, wf.ID, func(a portainer.Artifact) bool { return a.StackID == ownStackID }, src.ID, &gittypes.RepoConfig{
				URL:            src.Git.URL,
				Authentication: &gittypes.GitAuthentication{Username: "user", Password: password},
			})
		}

		require.NoError(t, save("initial"), "the stack being changed is the only consumer")
		require.ErrorIs(t, CheckSourceUpdateAccess(tx, userContext, src.ID, nil), ErrSourceSharedWithOthers)

		otherWf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: otherStackID, Files: files()}}}
		require.NoError(t, tx.Workflow().Create(otherWf))

		err := save(newCredential)
		require.ErrorIs(t, err, ErrSourceSharedWithOthers)
		require.ErrorIs(t, err, source.ErrNotEnoughPermission)

		stored, err := tx.Source().Read(userContext, src.ID)
		require.NoError(t, err)
		require.Equal(t, "initial", stored.Git.Authentication.Password)

		require.NoError(t, save("initial"), "unchanged settings do not update the source")

		// The role comes from a team policy on the environment group
		for _, stackID := range []portainer.StackID{ownStackID, otherStackID} {
			require.NoError(t, tx.Stack().Update(stackID, &portainer.Stack{ID: stackID, EndpointID: 1, CreatedBy: "admin", UpdatedBy: "owner"}))
		}
		require.NoError(t, CheckSourceUpdateAccess(tx, userContext, src.ID, nil))
		require.NoError(t, save(newCredential))

		lookupErr := errors.New("lookup failed")
		require.ErrorIs(t, CheckSourceUpdateAccess(failingStackTx{DataStoreTx: tx, err: lookupErr}, userContext, src.ID, nil), lookupErr)

		return nil
	}))
}
