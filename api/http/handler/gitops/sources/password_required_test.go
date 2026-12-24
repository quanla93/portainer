package sources

import (
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/pkg/fips"

	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/require"
)

// TestSourcePasswordRequiredWhenConnectionChanges covers the update and the connection test of a
// source that has a password, for an administrator and for the owner of the source
func TestSourcePasswordRequiredWhenConnectionChanges(t *testing.T) {
	t.Parallel()
	fips.InitFIPS(false)

	const storedURL = "https://github.com/org/repo"
	const otherURL = "https://git.example.com/org/repo"
	stored := &gittypes.GitAuthentication{Username: "alice", Password: "secret"}

	auth := func(username, password *string) *GitAuthenticationUpdatePayload {
		return &GitAuthenticationUpdatePayload{Username: username, Password: password}
	}

	tests := []struct {
		name          string
		noStoredAuth  bool
		storedSkipTLS bool
		payload       GitSourceUpdatePayload
		wantPassword  string
		wantRefused   bool
	}{
		{name: "other URL", payload: GitSourceUpdatePayload{URL: new(otherURL)}, wantRefused: true},
		{name: "other URL, new username only", payload: GitSourceUpdatePayload{URL: new(otherURL), Authentication: auth(new("bob"), nil)}, wantRefused: true},
		{name: "other host, non-ASCII letter", payload: GitSourceUpdatePayload{URL: new("https://g\u0130thub.com/org/repo")}, wantRefused: true},
		{name: "other host, encoded non-ASCII letter", payload: GitSourceUpdatePayload{URL: new("https://g%C4%B0thub.com/org/repo")}, wantRefused: true},
		{name: "other scheme", payload: GitSourceUpdatePayload{URL: new("http://github.com/org/repo")}, wantRefused: true},
		{name: "other port", payload: GitSourceUpdatePayload{URL: new("https://github.com:8443/org/repo")}, wantRefused: true},
		{name: "TLS verification turned off", payload: GitSourceUpdatePayload{TLSSkipVerify: new(true)}, wantRefused: true},
		{name: "same URL, TLS verification turned off", payload: GitSourceUpdatePayload{URL: new(storedURL), TLSSkipVerify: new(true)}, wantRefused: true},

		{name: "other URL with password", payload: GitSourceUpdatePayload{URL: new(otherURL), Authentication: auth(nil, new("new"))}, wantPassword: "new"},
		{name: "TLS verification turned off with password", payload: GitSourceUpdatePayload{TLSSkipVerify: new(true), Authentication: auth(nil, new("new"))}, wantPassword: "new"},
		{name: "other URL, authentication removed", payload: GitSourceUpdatePayload{URL: new(otherURL), Authentication: auth(nil, nil)}},
		{name: "other URL, empty password", payload: GitSourceUpdatePayload{URL: new(otherURL), Authentication: auth(nil, new(""))}},
		{name: "other URL, no stored password", noStoredAuth: true, payload: GitSourceUpdatePayload{URL: new(otherURL), TLSSkipVerify: new(true)}},
		{name: "same URL", payload: GitSourceUpdatePayload{URL: new(storedURL), TLSSkipVerify: new(false)}, wantPassword: "secret"},
		{name: "same URL written differently", payload: GitSourceUpdatePayload{URL: new("https://GitHub.com/org/repo.git/")}, wantPassword: "secret"},
		{name: "same URL, new username", payload: GitSourceUpdatePayload{URL: new(storedURL), Authentication: auth(new("bob"), nil)}, wantPassword: "secret"},
		{name: "TLS verification already off", storedSkipTLS: true, payload: GitSourceUpdatePayload{TLSSkipVerify: new(true)}, wantPassword: "secret"},
		{name: "TLS verification turned on", storedSkipTLS: true, payload: GitSourceUpdatePayload{TLSSkipVerify: new(false)}, wantPassword: "secret"},
	}

	users := []*portainer.User{
		{ID: 1, Username: "admin", Role: portainer.AdministratorRole},
		{ID: 2, Username: "owner", Role: portainer.StandardUserRole},
	}

	for _, tt := range tests {
		for _, user := range users {
			for _, update := range []bool{true, false} {
				name := tt.name + ", " + user.Username + ", test"
				if update {
					name = tt.name + ", " + user.Username + ", update"
				}

				t.Run(name, func(t *testing.T) {
					t.Parallel()
					_, store := datastore.MustNewTestStore(t, false, true)

					for _, u := range users {
						require.NoError(t, store.User().Create(&portainer.User{ID: u.ID, Username: u.Username, Role: u.Role}))
					}

					src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: storedURL, TLSSkipVerify: tt.storedSkipTLS}}
					if !tt.noStoredAuth {
						authentication := *stored
						src.Git.Authentication = &authentication
					}
					require.NoError(t, store.Source().Create(source.NewUserContext(users[1], nil), src))

					body, err := json.Marshal(tt.payload)
					require.NoError(t, err)

					req := buildSourceTestConnectionReq(t, user.ID, user.Role, int(src.ID), body)
					if update {
						req = buildUpdateReq(t, user.ID, int(src.ID), body)
						req = req.WithContext(buildSourceTestConnectionReq(t, user.ID, user.Role, int(src.ID), body).Context())
					}

					git := &recordingGitService{}
					rr := httptest.NewRecorder()
					newTestHandlerWithGit(t, store, git).ServeHTTP(rr, req)

					after, err := store.Source().Read(adminUserContext, src.ID)
					require.NoError(t, err)

					if tt.wantRefused {
						require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
						require.Contains(t, rr.Body.String(), "Enter the password again")
						require.Nil(t, git.lastAuth)
						require.Equal(t, storedURL, after.Git.URL)
						require.False(t, after.Git.TLSSkipVerify)
						require.Equal(t, stored, after.Git.Authentication)

						return
					}

					require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
					require.NotNil(t, git.lastAuth)
					require.Equal(t, tt.wantPassword, git.lastAuth.Password)
				})
			}
		}
	}
}
