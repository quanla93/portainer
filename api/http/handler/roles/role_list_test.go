package roles

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/stretchr/testify/require"
)

func TestRoleList_DoesNotNeedRolesInTheDatabase(t *testing.T) {
	t.Parallel()

	rr := httptest.NewRecorder()
	NewHandler(testhelpers.NewTestRequestBouncer()).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/roles", nil))
	require.Equal(t, http.StatusOK, rr.Code)

	var roles []portainer.Role
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&roles))
	require.Len(t, roles, 4)

	for i, role := range roles {
		require.Equal(t, portainer.RoleID(i+1), role.ID)
		require.Equal(t, i+1, role.Priority)
		require.NotEmpty(t, role.Name)
	}
}
