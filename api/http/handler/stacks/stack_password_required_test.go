package stacks

import (
	"context"
	"net/http"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices/source"

	"github.com/stretchr/testify/require"
)

type passwordGitService struct {
	portainer.GitService
	passwords []string
}

func (g *passwordGitService) LatestCommitID(_ context.Context, _, _, _, password string, _ bool) (string, error) {
	g.passwords = append(g.passwords, password)

	return "new-hash", nil
}

func TestStackGitSettings_PasswordRequiredWhenConnectionChanges(t *testing.T) {
	t.Parallel()

	const (
		updateGit   = "/stacks/1/git?endpointId=1"
		updateStack = "/stacks/1?endpointId=1"
		login       = `"RepositoryAuthentication":true,"RepositoryUsername":"user"`
	)

	for _, tt := range []struct {
		name         string
		method       string
		target       string
		payload      string
		wantPassword string
	}{
		{name: "git settings, other URL", method: http.MethodPost, target: updateGit, payload: `{` + login + `,"RepositoryURL":"https://git.example.com/org/repo"}`},
		{name: "git settings, TLS verification turned off", method: http.MethodPost, target: updateGit, payload: `{` + login + `,"TLSSkipVerify":true}`},
		{name: "git settings, other URL with password", method: http.MethodPost, target: updateGit, payload: `{` + login + `,"RepositoryURL":"https://git.example.com/org/repo","RepositoryPassword":"new"}`, wantPassword: "new"},
		{name: "git settings, same URL", method: http.MethodPost, target: updateGit, payload: `{` + login + `,"RepositoryURL":"https://github.com/org/repo.git"}`, wantPassword: "secret"},
		{name: "git settings, no URL", method: http.MethodPost, target: updateGit, payload: `{` + login + `}`, wantPassword: "secret"},
		{name: "Kubernetes stack, TLS verification turned off", method: http.MethodPut, target: updateStack, payload: `{` + login + `,"TLSSkipVerify":true}`},
		{name: "Kubernetes stack, TLS verification turned off with password", method: http.MethodPut, target: updateStack, payload: `{` + login + `,"TLSSkipVerify":true,"RepositoryPassword":"new"}`, wantPassword: "new"},
		{name: "Kubernetes stack, no change", method: http.MethodPut, target: updateStack, payload: `{` + login + `}`, wantPassword: "secret"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h, _, src, _ := newSourceChangeTest(t, portainer.KubernetesStack)
			git := &passwordGitService{}
			h.GitService = git

			rr := serveAsAdmin(h, tt.method, tt.target, tt.payload)

			if tt.wantPassword != "" {
				require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
				require.Equal(t, []string{tt.wantPassword}, git.passwords)

				return
			}

			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			require.Contains(t, rr.Body.String(), "Enter the password again")
			require.Empty(t, git.passwords)

			after, err := h.DataStore.Source().Read(source.InsecureNewAdminContext(), src.ID)
			require.NoError(t, err)
			require.Equal(t, "https://github.com/org/repo", after.Git.URL)
			require.False(t, after.Git.TLSSkipVerify)
		})
	}
}
