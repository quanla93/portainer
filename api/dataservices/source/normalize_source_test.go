package source

import (
	"testing"

	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/stretchr/testify/require"
)

func TestSameGitConnection_HostLetters(t *testing.T) {
	t.Parallel()

	f := func(otherURL string, same bool) {
		t.Helper()

		stored := &gittypes.GitSource{
			URL:            "https://github.com/org/repo",
			Authentication: &gittypes.GitAuthentication{Username: "user", Password: "secret"},
		}
		other := &gittypes.GitSource{URL: otherURL, Authentication: stored.Authentication}

		require.Equal(t, same, SameGitConnection(stored, other))

		if same {
			require.NoError(t, CheckStoredPasswordReuse(stored, other))
		} else {
			require.ErrorIs(t, CheckStoredPasswordReuse(stored, other), ErrPasswordRequired)
		}
	}

	f("https://GitHub.COM/org/repo", true)
	f("https://g\u0130thub.com/org/repo", false)
	f("https://g%C4%B0thub.com/org/repo", false)
}
