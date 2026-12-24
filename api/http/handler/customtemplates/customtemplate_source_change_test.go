package customtemplates

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/http/security"

	"github.com/stretchr/testify/require"
)

type hookGitService struct {
	portainer.GitService
	onClone   func()
	cloneErr  error
	latestErr error
}

func (g *hookGitService) CloneRepository(_ context.Context, destination, _, _, _, _ string, _ bool) error {
	if g.onClone != nil {
		g.onClone()
	}

	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}

	if err := os.WriteFile(filesystem.JoinPaths(destination, filesystem.ComposeFileDefaultName), []byte("new"), 0o600); err != nil {
		return err
	}

	return g.cloneErr
}

func (g *hookGitService) LatestCommitID(context.Context, string, string, string, string, bool) (string, error) {
	return "hash", g.latestErr
}

func TestCustomTemplate_SourceChangedDuringClone(t *testing.T) {
	t.Parallel()

	const templateID = "1"

	for _, tc := range []struct {
		name   string
		update bool
		change func(src *portainer.Source)
		want   int
	}{
		{name: "create, not changed", want: http.StatusOK},
		{name: "create, URL", change: func(src *portainer.Source) { src.Git.URL = "https://github.com/org/other" }, want: http.StatusConflict},
		{name: "create, credentials", change: func(src *portainer.Source) {
			src.Git.Authentication = &gittypes.GitAuthentication{Username: "user", Password: "secret"}
		}, want: http.StatusConflict},
		{name: "create, TLS setting", change: func(src *portainer.Source) { src.Git.TLSSkipVerify = true }, want: http.StatusConflict},
		{name: "update, not changed", update: true, want: http.StatusOK},
		{name: "update, URL", update: true, change: func(src *portainer.Source) { src.Git.URL = "https://github.com/org/other" }, want: http.StatusConflict},
		{name: "update, credentials", update: true, change: func(src *portainer.Source) {
			src.Git.Authentication = &gittypes.GitAuthentication{Username: "user", Password: "secret"}
		}, want: http.StatusConflict},
		{name: "update, TLS setting", update: true, change: func(src *portainer.Source) { src.Git.TLSSkipVerify = true }, want: http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler, store, fileService := newTestHandler(t)

			src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "https://github.com/org/repo"}}
			require.NoError(t, store.Source().Create(adminUserContext, src))

			handler.GitService = &hookGitService{onClone: func() {
				if tc.change == nil {
					return
				}

				changed, err := store.Source().Read(adminUserContext, src.ID)
				require.NoError(t, err)
				tc.change(changed)
				require.NoError(t, store.Source().Update(adminUserContext, changed.ID, changed))
			}}

			projectPath := fileService.GetCustomTemplateProjectPath(templateID)
			entryPath := filesystem.JoinPaths(projectPath, filesystem.ComposeFileDefaultName)
			rr := httptest.NewRecorder()

			var req *http.Request
			if tc.update {
				require.NoError(t, os.MkdirAll(projectPath, 0o755))
				require.NoError(t, os.WriteFile(entryPath, []byte("old"), 0o600))
				require.NoError(t, store.CustomTemplate().Create(&portainer.CustomTemplate{ID: 1, Title: "old", ProjectPath: projectPath, CreatedByUserID: 1}))

				req = updateTemplateRequest(t, templateID, customTemplateUpdatePayload{
					Title: "new", Description: "description", SourceID: src.ID,
					Type: portainer.DockerComposeStack, Platform: portainer.CustomTemplatePlatformLinux,
				}, &security.RestrictedRequestContext{UserID: 1, IsAdmin: true})
			} else {
				req = createTemplateRequest(t, "repository", customTemplateFromGitRepositoryPayload{
					Title: "new", Description: "description", SourceID: src.ID,
					Type: portainer.DockerComposeStack, Platform: portainer.CustomTemplatePlatformLinux,
				}, 1, portainer.AdministratorRole)
			}

			got := http.StatusOK
			run := handler.customTemplateCreate
			if tc.update {
				run = handler.customTemplateUpdate
			}
			if httpErr := run(rr, req); httpErr != nil {
				got = httpErr.StatusCode
			}
			require.Equal(t, tc.want, got)

			templates, err := store.CustomTemplate().ReadAll()
			require.NoError(t, err)

			content, readErr := os.ReadFile(entryPath)

			if tc.want == http.StatusOK {
				require.Len(t, templates, 1)
				require.Equal(t, src.ID, templates[0].Artifact.Files[0].SourceID)
				require.NoError(t, readErr)
				require.Equal(t, "new", string(content))

				return
			}

			if !tc.update {
				require.Empty(t, templates)
				require.ErrorIs(t, readErr, os.ErrNotExist)

				return
			}

			require.Equal(t, "old", templates[0].Title)
			require.Nil(t, templates[0].Artifact)
			require.NoError(t, readErr)
			require.Equal(t, "old", string(content))
		})
	}
}
