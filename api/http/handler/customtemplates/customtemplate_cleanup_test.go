package customtemplates

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/http/security"

	"github.com/stretchr/testify/require"
)

// failingCommitStore runs write transactions but never commits them
type failingCommitStore struct {
	dataservices.DataStore
}

func (s failingCommitStore) UpdateTx(fn func(dataservices.DataStoreTx) error) error {
	return s.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := fn(tx); err != nil {
			return err
		}

		return errors.New("commit failed")
	})
}

func TestCustomTemplateCreate_FilesRemovedOnError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		method       string
		gitService   hookGitService
		title        string
		composeFile  string
		failedCommit bool
	}{
		{name: "partial clone", method: "repository", gitService: hookGitService{cloneErr: gittypes.ErrSymlinkDetected}},
		{name: "latest commit", method: "repository", gitService: hookGitService{latestErr: errors.New("unreachable")}},
		{name: "missing compose file", method: "repository", composeFile: "missing.yml"},
		{name: "duplicate title, repository", method: "repository", title: "existing"},
		{name: "duplicate title, string", method: "string", title: "existing"},
		{name: "save, repository", method: "repository", failedCommit: true},
		{name: "save, string", method: "string", failedCommit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler, store, fileService := newTestHandler(t)
			handler.GitService = &tc.gitService

			src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "https://github.com/org/repo"}}
			require.NoError(t, store.Source().Create(adminUserContext, src))
			require.NoError(t, store.CustomTemplate().Create(&portainer.CustomTemplate{ID: 100, Title: "existing"}))

			if tc.failedCommit {
				handler.DataStore = failingCommitStore{store}
			}

			title := "new"
			if tc.title != "" {
				title = tc.title
			}

			var payload any = customTemplateFromGitRepositoryPayload{
				Title: title, Description: "description", SourceID: src.ID, ComposeFilePathInRepository: tc.composeFile,
				Type: portainer.DockerComposeStack, Platform: portainer.CustomTemplatePlatformLinux,
			}
			if tc.method == "string" {
				payload = customTemplateFromFileContentPayload{
					Title: title, Description: "description", FileContent: "new",
					Type: portainer.DockerComposeStack, Platform: portainer.CustomTemplatePlatformLinux,
				}
			}

			httpErr := handler.customTemplateCreate(httptest.NewRecorder(), createTemplateRequest(t, tc.method, payload, 1, portainer.AdministratorRole))
			require.NotNil(t, httpErr)
			require.Equal(t, http.StatusInternalServerError, httpErr.StatusCode)

			templates, err := store.CustomTemplate().ReadAll()
			require.NoError(t, err)
			require.Len(t, templates, 1)

			entries, err := os.ReadDir(fileService.GetCustomTemplateProjectPath(""))
			if !errors.Is(err, os.ErrNotExist) {
				require.NoError(t, err)
			}
			require.Empty(t, entries)
		})
	}
}

func TestCustomTemplateUpdate_FilesRestoredOnError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		fileContent  string
		gitService   hookGitService
		failedCommit bool
		missingFile  bool
	}{
		{name: "partial clone", gitService: hookGitService{cloneErr: gittypes.ErrSymlinkDetected}},
		{name: "latest commit", gitService: hookGitService{latestErr: errors.New("unreachable")}},
		{name: "save, repository", failedCommit: true},
		{name: "save, file content", fileContent: "new", failedCommit: true},
		{name: "save, file content without a previous file", fileContent: "new", failedCommit: true, missingFile: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler, store, fileService := newTestHandler(t)
			handler.GitService = &tc.gitService

			src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "https://github.com/org/repo"}}
			require.NoError(t, store.Source().Create(adminUserContext, src))

			projectPath := fileService.GetCustomTemplateProjectPath("1")
			entryPath := filesystem.JoinPaths(projectPath, filesystem.ComposeFileDefaultName)
			require.NoError(t, os.MkdirAll(projectPath, 0o755))
			if !tc.missingFile {
				require.NoError(t, os.WriteFile(entryPath, []byte("old"), 0o600))
			}
			require.NoError(t, store.CustomTemplate().Create(&portainer.CustomTemplate{
				ID: 1, Title: "old", ProjectPath: projectPath, EntryPoint: filesystem.ComposeFileDefaultName, CreatedByUserID: 1,
			}))

			if tc.failedCommit {
				handler.DataStore = failingCommitStore{store}
			}

			payload := customTemplateUpdatePayload{
				Title: "new", Description: "description", FileContent: tc.fileContent,
				Type: portainer.DockerComposeStack, Platform: portainer.CustomTemplatePlatformLinux,
			}
			if tc.fileContent == "" {
				payload.SourceID = src.ID
			}

			httpErr := handler.customTemplateUpdate(httptest.NewRecorder(), updateTemplateRequest(t, "1", payload, &security.RestrictedRequestContext{UserID: 1, IsAdmin: true}))
			require.NotNil(t, httpErr)
			require.Equal(t, http.StatusInternalServerError, httpErr.StatusCode)

			require.NoDirExists(t, projectPath+"-old")

			if tc.missingFile {
				require.NoFileExists(t, entryPath)
				return
			}

			content, err := os.ReadFile(entryPath)
			require.NoError(t, err)
			require.Equal(t, "old", string(content))
		})
	}
}
