package stacks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/gitops/workflows"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/pkg/fips"

	"github.com/stretchr/testify/require"
)

const changedSourceURL = "https://github.com/org/other"

type hookGitService struct {
	portainer.GitService
	onClone  func()
	onLatest func()
}

func (g *hookGitService) CloneRepository(_ context.Context, destination, _, _, _, _ string, _ bool) error {
	if g.onClone != nil {
		g.onClone()
	}

	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}

	return os.WriteFile(filesystem.JoinPaths(destination, "stack.yml"), []byte("new: content\n"), 0o600)
}

func (g *hookGitService) LatestCommitID(context.Context, string, string, string, string, bool) (string, error) {
	if g.onLatest != nil {
		g.onLatest()
	}

	return "new-hash", nil
}

type hookKubernetesDeployer struct {
	portainer.KubernetesDeployer
	onDeploy func()
}

func (d *hookKubernetesDeployer) Deploy(context.Context, portainer.UserID, *portainer.Endpoint, []string, string) (string, error) {
	d.onDeploy()

	return "", nil
}

// newSourceChangeTest creates a git stack and returns a function that changes its source
func newSourceChangeTest(t *testing.T, stackType portainer.StackType) (*Handler, *portainer.Stack, *portainer.Source, func()) {
	t.Helper()
	fips.InitFIPS(false)

	h, store, _ := newStackDeleteHandler(t)
	_, err := mockCreateUser(store)
	require.NoError(t, err)
	endpoint, err := mockCreateEndpoint(store)
	require.NoError(t, err)

	h.FileService, err = filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	adminContext := source.InsecureNewAdminContext()

	src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{
		URL:            "https://github.com/org/repo",
		Authentication: &gittypes.GitAuthentication{Username: "user", Password: "secret"},
	}}
	require.NoError(t, store.Source().Create(adminContext, src))

	wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: 1, Files: []portainer.ArtifactFile{{SourceID: src.ID, Path: "stack.yml", Hash: "old-hash"}}}}}
	require.NoError(t, store.Workflow().Create(wf))

	projectPath := filesystem.JoinPaths(t.TempDir(), "project")
	require.NoError(t, os.MkdirAll(projectPath, 0o755))
	require.NoError(t, os.WriteFile(filesystem.JoinPaths(projectPath, "stack.yml"), []byte("old: content\n"), 0o600))

	stack := &portainer.Stack{ID: 1, Name: "stack", Namespace: "default", EndpointID: endpoint.ID, Type: stackType, ProjectPath: projectPath, EntryPoint: "stack.yml", WorkflowID: wf.ID, CreatedBy: "admin"}
	require.NoError(t, store.Stack().Create(stack))

	return h, stack, src, func() {
		changed, err := store.Source().Read(adminContext, src.ID)
		require.NoError(t, err)
		changed.Git.URL = changedSourceURL
		require.NoError(t, store.Source().Update(adminContext, changed.ID, changed))
	}
}

func requireSourceChangeKept(t *testing.T, h *Handler, stack *portainer.Stack, sourceID portainer.SourceID) {
	t.Helper()

	sources, err := h.DataStore.Source().ReadAll(source.InsecureNewAdminContext())
	require.NoError(t, err)
	require.Len(t, sources, 1)
	require.Equal(t, changedSourceURL, sources[0].Git.URL)

	wf, err := h.DataStore.Workflow().Read(stack.WorkflowID)
	require.NoError(t, err)
	require.Equal(t, sourceID, wf.Artifacts[0].Files[0].SourceID)
	require.Equal(t, "old-hash", wf.Artifacts[0].Files[0].Hash)

	stored, err := h.DataStore.Stack().Read(stack.ID)
	require.NoError(t, err)
	require.Empty(t, stored.UpdatedBy)
}

func serveAsAdmin(h *Handler, method, target, body string) *httptest.ResponseRecorder {
	req := mockCreateStackRequestWithSecurityContext(method, target, strings.NewReader(body))
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: 1, Username: "admin", Role: portainer.AdministratorRole}))

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	return rr
}

func TestStackGitRedeploy_SourceChangedDuringClone(t *testing.T) {
	t.Parallel()

	for _, stackType := range []portainer.StackType{portainer.DockerComposeStack, portainer.DockerSwarmStack, portainer.KubernetesStack} {
		h, stack, src, changeSource := newSourceChangeTest(t, stackType)
		h.GitService = &hookGitService{onClone: changeSource}
		h.KubernetesDeployer = &hookKubernetesDeployer{onDeploy: func() { t.Error("the stack must not be deployed") }}

		rr := serveAsAdmin(h, http.MethodPut, "/stacks/1/git/redeploy?endpointId=1", "{}")
		require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())

		requireSourceChangeKept(t, h, stack, src.ID)

		content, err := os.ReadFile(filesystem.JoinPaths(stack.ProjectPath, "stack.yml"))
		require.NoError(t, err)
		require.Equal(t, "old: content\n", string(content))
	}
}

func TestStackGitRedeploy_SourceChangedDuringKubernetesDeployment(t *testing.T) {
	t.Parallel()

	h, stack, src, changeSource := newSourceChangeTest(t, portainer.KubernetesStack)
	h.GitService = &hookGitService{}
	h.KubernetesDeployer = &hookKubernetesDeployer{onDeploy: changeSource}

	rr := serveAsAdmin(h, http.MethodPut, "/stacks/1/git/redeploy?endpointId=1", "{}")
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())

	requireSourceChangeKept(t, h, stack, src.ID)
}

func TestStackUpdateGit_SourceChangedDuringUpdate(t *testing.T) {
	t.Parallel()

	h, stack, src, changeSource := newSourceChangeTest(t, portainer.KubernetesStack)
	h.GitService = &hookGitService{onLatest: changeSource}

	payload := `{"RepositoryURL":"https://github.com/org/repo","RepositoryAuthentication":true,"RepositoryUsername":"user"}`

	rr := serveAsAdmin(h, http.MethodPost, "/stacks/1/git?endpointId=1", payload)
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())

	requireSourceChangeKept(t, h, stack, src.ID)
}

func TestSourceCanBeUpdatedAfterStackDeletion(t *testing.T) {
	t.Parallel()

	for name, deleteStack := range map[string]func(*Handler, *portainer.Stack) error{
		"by ID": func(h *Handler, _ *portainer.Stack) error {
			if rr := serveAsAdmin(h, http.MethodDelete, "/stacks/1?endpointId=1", ""); rr.Code != http.StatusNoContent {
				return errors.New(rr.Body.String())
			}

			return nil
		},
		"by name": func(h *Handler, _ *portainer.Stack) error {
			if rr := serveAsAdmin(h, http.MethodDelete, "/stacks/name/stack?endpointId=1&namespace=default", ""); rr.Code != http.StatusNoContent {
				return errors.New(rr.Body.String())
			}

			return nil
		},
		"duplicate of a Swarm stack": func(h *Handler, stack *portainer.Stack) error {
			return h.checkAndCleanStackDupFromSwarm(nil, nil, nil, 1, stack)
		},
	} {
		h, stack, src, _ := newSourceChangeTest(t, portainer.KubernetesStack)

		access := func() error {
			return h.DataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
				owner := source.NewUserContext(&portainer.User{ID: 2, Role: portainer.StandardUserRole}, nil)
				return workflows.CheckSourceUpdateAccess(tx, owner, src.ID, nil)
			})
		}

		require.ErrorIs(t, access(), workflows.ErrSourceSharedWithOthers, name)
		require.NoError(t, deleteStack(h, stack), name)
		require.NoError(t, access(), name)
	}
}
