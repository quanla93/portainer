package stackbuilders

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/gitops/workflows"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/stacks/deployments"
	"github.com/portainer/portainer/pkg/fips"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/stretchr/testify/require"
)

func init() {
	fips.InitFIPS(false)
}

const (
	testComposeFile  = "docker-compose.yml"
	testManifestFile = "manifest.yml"
)

type hookGitService struct {
	portainer.GitService
	onClone func()
}

func (g *hookGitService) CloneRepository(_ context.Context, destination, _, _, _, _ string, _ bool) error {
	if g.onClone != nil {
		g.onClone()
	}

	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}

	if err := os.WriteFile(filesystem.JoinPaths(destination, testComposeFile), []byte("services: {}\n"), 0o600); err != nil {
		return err
	}

	return os.WriteFile(filesystem.JoinPaths(destination, testManifestFile), []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: test\n"), 0o600)
}

func (g *hookGitService) LatestCommitID(context.Context, string, string, string, string, bool) (string, error) {
	return "hash", nil
}

// hookDeployer stands in for the Docker and the Kubernetes deployers
type hookDeployer struct {
	deployments.StackDeployer
	portainer.KubernetesDeployer
	onDeploy func() error
}

func (d *hookDeployer) GetDockerClientFactory() *dockerclient.ClientFactory { return nil }

func (d *hookDeployer) DeployComposeStack(context.Context, *portainer.Stack, *portainer.Endpoint, []portainer.Registry, bool, bool, bool) error {
	return d.onDeploy()
}

func (d *hookDeployer) DeploySwarmStack(context.Context, *portainer.Stack, *portainer.Endpoint, []portainer.Registry, bool, bool) error {
	return d.onDeploy()
}

func (d *hookDeployer) Deploy(context.Context, portainer.UserID, *portainer.Endpoint, []string, string) (string, error) {
	return "", d.onDeploy()
}

type sourceChangeFixture struct {
	store    *datastore.Store
	src      *portainer.Source
	git      *hookGitService
	deployer *hookDeployer
	create   func(kind string, payload StackPayload) (*portainer.Stack, *httperror.HandlerError)
	// ownerAccess is the result of the access check for the owner of the source, who is not the author of the stack
	ownerAccess func() error
}

func newSourceChangeFixture(t *testing.T) *sourceChangeFixture {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, true, false)

	admin := &portainer.User{Username: "admin", Role: portainer.AdministratorRole}
	require.NoError(t, store.User().Create(admin))
	owner := &portainer.User{Username: "owner", Role: portainer.StandardUserRole}
	require.NoError(t, store.User().Create(owner))

	endpoint := &portainer.Endpoint{ID: 1, GroupID: 1}
	require.NoError(t, store.Endpoint().Create(endpoint))

	ownerContext := source.NewUserContext(owner, nil)
	src := &portainer.Source{Type: portainer.SourceTypeGit, Public: true, Git: &gittypes.GitSource{
		URL:            "https://github.com/org/repo",
		Authentication: &gittypes.GitAuthentication{Username: "user", Password: "secret"},
	}}
	require.NoError(t, store.Source().Create(ownerContext, src))

	fileService, err := filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	f := &sourceChangeFixture{store: store, src: src, git: &hookGitService{}, deployer: &hookDeployer{onDeploy: func() error { return nil }}}

	f.ownerAccess = func() error {
		return store.ViewTx(func(tx dataservices.DataStoreTx) error {
			return workflows.CheckSourceUpdateAccess(tx, ownerContext, src.ID, nil)
		})
	}

	f.create = func(kind string, payload StackPayload) (*portainer.Stack, *httperror.HandlerError) {
		payload.Name = "stack"
		securityContext := &security.RestrictedRequestContext{UserID: admin.ID, IsAdmin: true, User: admin}

		switch kind {
		case "compose":
			payload.ComposeFile = testComposeFile
			builder := CreateComposeStackGitBuilder(securityContext, store, fileService, f.git, nil, f.deployer)
			return BuildAndAsyncDeploy(t.Context(), store, builder, &payload, endpoint, admin.ID)
		case "swarm":
			payload.ComposeFile = testComposeFile
			builder := CreateSwarmStackGitBuilder(securityContext, store, fileService, f.git, nil, f.deployer)
			return BuildAndAsyncDeploy(t.Context(), store, builder, &payload, endpoint, admin.ID)
		default:
			payload.StackName = "stack"
			payload.Namespace = "default"
			payload.ManifestFile = testManifestFile
			builder := CreateKubernetesStackGitBuilder(store, fileService, f.git, nil, f.deployer, f.deployer, admin)
			return BuildAndDeploy(t.Context(), store, builder, &payload, endpoint, admin.ID)
		}
	}

	return f
}

func TestStackCreation_SourceChangedDuringClone(t *testing.T) {
	t.Parallel()

	update := func(change func(src *portainer.Source)) func(*testing.T, *sourceChangeFixture) {
		return func(t *testing.T, f *sourceChangeFixture) {
			src, err := f.store.Source().Read(adminUserContext, f.src.ID)
			require.NoError(t, err)
			change(src)
			require.NoError(t, f.store.Source().Update(adminUserContext, src.ID, src))
		}
	}

	for _, tc := range []struct {
		name     string
		change   func(*testing.T, *sourceChangeFixture)
		conflict bool
	}{
		{name: "not changed", change: func(*testing.T, *sourceChangeFixture) {}},
		{name: "renamed", change: update(func(src *portainer.Source) { src.Name = "renamed" })},
		{name: "same URL written differently", change: update(func(src *portainer.Source) { src.Git.URL += ".git" })},
		{name: "URL", change: update(func(src *portainer.Source) { src.Git.URL = "https://github.com/org/other" }), conflict: true},
		{name: "username", change: update(func(src *portainer.Source) { src.Git.Authentication.Username = "other" }), conflict: true},
		{name: "password", change: update(func(src *portainer.Source) { src.Git.Authentication.Password = "other" }), conflict: true},
		{name: "authentication removed", change: update(func(src *portainer.Source) { src.Git.Authentication = nil }), conflict: true},
		{name: "TLS setting", change: update(func(src *portainer.Source) { src.Git.TLSSkipVerify = true }), conflict: true},
		{name: "deleted", conflict: true, change: func(t *testing.T, f *sourceChangeFixture) {
			require.NoError(t, f.store.Source().Delete(adminUserContext, f.src.ID))
		}},
	} {
		for _, kind := range []string{"compose", "swarm", "kubernetes"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				t.Parallel()

				f := newSourceChangeFixture(t)
				f.git.onClone = func() { tc.change(t, f) }

				deployed := make(chan struct{}, 1)
				f.deployer.onDeploy = func() error {
					deployed <- struct{}{}
					return nil
				}

				payload := StackPayload{}
				payload.SourceID = f.src.ID

				stack, httpErr := f.create(kind, payload)

				if !tc.conflict {
					require.Nil(t, httpErr)
					<-deployed
					waitForStackStatus(t, f.store, stack.ID, portainer.StackStatusActive)

					return
				}

				require.NotNil(t, httpErr)
				require.Equal(t, http.StatusConflict, httpErr.StatusCode)
				require.ErrorIs(t, httpErr.Err, workflows.ErrSourceChanged)
				require.Empty(t, deployed)

				stacks, err := f.store.Stack().ReadAll()
				require.NoError(t, err)
				require.Empty(t, stacks)

				wfs, err := f.store.Workflow().ReadAll()
				require.NoError(t, err)
				require.Empty(t, wfs)
			})
		}
	}
}

func TestKubernetesStackCreation_SourceIsLockedDuringDeployment(t *testing.T) {
	t.Parallel()

	for _, inline := range []bool{false, true} {
		for _, deployErr := range []error{nil, errors.New("deployment failed")} {
			f := newSourceChangeFixture(t)

			var duringDeployment error
			f.deployer.onDeploy = func() error {
				duringDeployment = f.ownerAccess()
				return deployErr
			}

			payload := StackPayload{}
			if inline {
				payload.URL, payload.Authentication, payload.Username, payload.Password = f.src.Git.URL, true, "user", "secret"
			} else {
				payload.SourceID = f.src.ID
			}

			require.NoError(t, f.ownerAccess())

			_, httpErr := f.create("kubernetes", payload)
			require.ErrorIs(t, duringDeployment, workflows.ErrSourceSharedWithOthers)

			if deployErr == nil {
				require.Nil(t, httpErr)
				require.ErrorIs(t, f.ownerAccess(), workflows.ErrSourceSharedWithOthers)

				continue
			}

			require.NotNil(t, httpErr)
			require.NoError(t, f.ownerAccess(), "a failed creation leaves nothing that uses the source")

			wfs, err := f.store.Workflow().ReadAll()
			require.NoError(t, err)
			require.Empty(t, wfs)
		}
	}
}
