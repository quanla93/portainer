package workflows

import (
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/stretchr/testify/require"
)

func TestSourcesAreMatchedByTLSSetting(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, false, false)
	userContext := source.InsecureNewAdminContext()

	newSource := func(tlsSkipVerify bool) *portainer.Source {
		return &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{
			URL:            "https://github.com/org/repo",
			Authentication: &gittypes.GitAuthentication{Username: "user", Password: "secret"},
			TLSSkipVerify:  tlsSkipVerify,
		}}
	}

	require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		nonStrict := newSource(true)
		require.NoError(t, tx.Source().Create(userContext, nonStrict))

		strict, err := FindOrCreateGitSource(tx, userContext, newSource(false))
		require.NoError(t, err)
		require.NotEqual(t, nonStrict.ID, strict.ID)
		require.False(t, strict.Git.TLSSkipVerify)

		for _, src := range []*portainer.Source{nonStrict, strict} {
			found, err := FindOrCreateGitSource(tx, userContext, newSource(src.Git.TLSSkipVerify))
			require.NoError(t, err)
			require.Equal(t, src.ID, found.ID)

			require.ErrorIs(t, tx.Source().Create(userContext, newSource(src.Git.TLSSkipVerify)), source.ErrDuplicateSource)
			require.NoError(t, tx.Source().Update(userContext, src.ID, src), "both sources can be saved again")
		}

		strict.Git.TLSSkipVerify = true
		require.ErrorIs(t, tx.Source().Update(userContext, strict.ID, strict), source.ErrDuplicateSource)

		return nil
	}))
}
