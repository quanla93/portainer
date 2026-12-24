package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/jwt"

	"github.com/stretchr/testify/require"
)

type stubOAuthService struct {
	username string
	claims   map[string]any
}

func (s stubOAuthService) Authenticate(ctx context.Context, code string, configuration *portainer.OAuthSettings) (string, map[string]any, error) {
	return s.username, s.claims, nil
}

func TestValidateOAuth_UsernameMatching(t *testing.T) {
	t.Parallel()

	f := func(existingUsername, oauthUsername string, autoCreateUsers bool, expectedStatus int, expectedUsername string) {
		t.Helper()

		_, dataStore := datastore.MustNewTestStore(t, true, false)

		settings, err := dataStore.Settings().Settings()
		require.NoError(t, err)
		settings.AuthenticationMethod = portainer.AuthenticationOAuth
		settings.OAuthSettings.OAuthAutoCreateUsers = autoCreateUsers
		require.NoError(t, dataStore.Settings().UpdateSettings(settings))

		require.NoError(t, dataStore.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))

		existing := &portainer.User{Username: existingUsername, Role: portainer.AdministratorRole}
		require.NoError(t, dataStore.User().Create(existing))

		jwtService, err := jwt.NewService("1h", dataStore)
		require.NoError(t, err)

		handler := &Handler{
			DataStore:    dataStore,
			OAuthService: stubOAuthService{username: oauthUsername},
			JWTService:   jwtService,
		}

		req := httptest.NewRequest(http.MethodPost, "/auth/oauth/validate", strings.NewReader(`{"Code":"code"}`))
		req.Header.Set("Content-Type", "application/json")

		handlerErr := handler.validateOAuth(httptest.NewRecorder(), req)
		if expectedStatus != http.StatusOK {
			require.NotNil(t, handlerErr)
			require.Equal(t, expectedStatus, handlerErr.StatusCode)

			return
		}
		require.Nil(t, handlerErr)

		signedIn, err := dataStore.User().UserByUsername(oauthUsername)
		require.NoError(t, err)
		require.Equal(t, expectedUsername, signedIn.Username)

		stored, err := dataStore.User().Read(existing.ID)
		require.NoError(t, err)
		require.Equal(t, existingUsername, stored.Username)
	}

	// ASCII case differences still sign in as the existing user
	f("secure", "SECURE", false, http.StatusOK, "secure")

	// A name stored lowercase still signs in when the IdP sends it with an accented capital
	f("\u00E9ric", "\u00C9ric", false, http.StatusOK, "\u00E9ric")

	// A long s look-alike is a different identity and is not provisioned
	f("secure", "\u017Fecure", false, http.StatusForbidden, "")

	// A kelvin sign look-alike is created as its own user, not stored under the existing name
	f("kate", "\u212Aate", true, http.StatusOK, "\u212Aate")
}

func TestSyncUserTeamsWithOAuthClaims(t *testing.T) {
	t.Parallel()

	const (
		mappedTeam portainer.TeamID = iota + 1
		otherMappedTeam
		unmappedTeam
		defaultTeam
	)

	mapTo := func(team portainer.TeamID, regex string) portainer.OAuthClaimMapping {
		return portainer.OAuthClaimMapping{ClaimValRegex: regex, Team: team}
	}
	groups := func(values ...any) map[string]any {
		return map[string]any{"groups": values}
	}
	admins := []portainer.OAuthClaimMapping{mapTo(mappedTeam, "admins")}

	tests := []struct {
		name        string
		disabled    bool
		noClaimName bool
		mappings    []portainer.OAuthClaimMapping
		defaultTeam portainer.TeamID
		claims      map[string]any
		initial     []portainer.TeamID
		expected    []portainer.TeamID
	}{
		{name: "partial match with prefix is rejected", mappings: admins, claims: groups("not-admins")},
		{name: "partial match with suffix is rejected", mappings: admins, claims: groups("admins-readonly")},
		{name: "partial match revokes the mapped team", mappings: admins, claims: groups("not-admins"), initial: []portainer.TeamID{mappedTeam}},
		{name: "full match", mappings: admins, claims: groups("users", "admins"), expected: []portainer.TeamID{mappedTeam}},
		{name: "explicit wildcard still matches a substring", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, ".*admins.*")}, claims: groups("not-admins"), expected: []portainer.TeamID{mappedTeam}},
		{name: "alternation matches its last branch", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "admins|ops")}, claims: groups("ops"), expected: []portainer.TeamID{mappedTeam}},
		{name: "alternation is anchored on every branch", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "admins|ops")}, claims: groups("admins-readonly", "devops")},
		{name: "already anchored pattern matches", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "^admins$")}, claims: groups("admins"), expected: []portainer.TeamID{mappedTeam}},
		{name: "already anchored pattern rejects a partial match", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "^admins$")}, claims: groups("not-admins")},
		{name: "unbalanced pattern stays invalid", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "admins)|(ops")}, claims: groups("admins-readonly")},
		{name: "empty list claim revokes mapped teams only", mappings: admins, claims: groups(), initial: []portainer.TeamID{mappedTeam, unmappedTeam}, expected: []portainer.TeamID{unmappedTeam}},
		{name: "empty string claim never matches", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, ".*")}, claims: map[string]any{"groups": ""}, initial: []portainer.TeamID{mappedTeam}},
		{name: "missing claim revokes mapped teams only", mappings: admins, claims: map[string]any{"sub": "user"}, initial: []portainer.TeamID{mappedTeam, unmappedTeam}, expected: []portainer.TeamID{unmappedTeam}},
		{name: "missing claim assigns the default team", mappings: admins, defaultTeam: defaultTeam, initial: []portainer.TeamID{mappedTeam}, expected: []portainer.TeamID{defaultTeam}},
		{name: "unsupported claim type revokes mapped teams", mappings: admins, claims: map[string]any{"groups": 42.0}, initial: []portainer.TeamID{mappedTeam}},
		{name: "string claim", mappings: admins, claims: map[string]any{"groups": "admins"}, expected: []portainer.TeamID{mappedTeam}},
		{name: "unmapped team is kept on match", mappings: admins, claims: groups("admins"), initial: []portainer.TeamID{unmappedTeam}, expected: []portainer.TeamID{mappedTeam, unmappedTeam}},
		{name: "default team is not assigned on match", mappings: admins, defaultTeam: defaultTeam, claims: groups("admins"), expected: []portainer.TeamID{mappedTeam}},
		{name: "mapped default team is kept when nothing matches", mappings: admins, defaultTeam: mappedTeam, claims: groups("users"), initial: []portainer.TeamID{mappedTeam}, expected: []portainer.TeamID{mappedTeam}},
		{name: "mapped default team is assigned when nothing matches", mappings: admins, defaultTeam: mappedTeam, claims: groups("users"), expected: []portainer.TeamID{mappedTeam}},
		{name: "mapped default team is revoked when another team matches", mappings: []portainer.OAuthClaimMapping{mapTo(mappedTeam, "admins"), mapTo(otherMappedTeam, "ops")}, defaultTeam: mappedTeam, claims: groups("ops"), initial: []portainer.TeamID{mappedTeam}, expected: []portainer.TeamID{otherMappedTeam}},
		{name: "auto-mapping disabled changes nothing", disabled: true, mappings: admins, defaultTeam: defaultTeam, claims: groups("users"), initial: []portainer.TeamID{mappedTeam}, expected: []portainer.TeamID{mappedTeam}},
		{name: "empty claim name changes nothing", noClaimName: true, mappings: admins, defaultTeam: defaultTeam, claims: groups("users"), initial: []portainer.TeamID{mappedTeam}, expected: []portainer.TeamID{mappedTeam}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, dataStore := datastore.MustNewTestStore(t, true, false)

			user := &portainer.User{Username: "user", Role: portainer.StandardUserRole}
			require.NoError(t, dataStore.User().Create(user))

			// The leader role shows that a kept membership is left untouched instead of being recreated
			for _, teamID := range tt.initial {
				require.NoError(t, dataStore.TeamMembership().Create(&portainer.TeamMembership{UserID: user.ID, TeamID: teamID, Role: portainer.TeamLeader}))
			}

			settings := &portainer.OAuthSettings{
				OAuthAutoMapTeamMemberships: !tt.disabled,
				DefaultTeamID:               tt.defaultTeam,
				TeamMemberships: portainer.OAuthTeamMemberships{
					OAuthClaimName:     "groups",
					OAuthClaimMappings: tt.mappings,
				},
			}
			if tt.noClaimName {
				settings.TeamMemberships.OAuthClaimName = ""
			}

			handler := &Handler{DataStore: dataStore}
			require.NoError(t, handler.syncUserTeamsWithOAuthClaims(user, tt.claims, settings))

			memberships, err := dataStore.TeamMembership().TeamMembershipsByUserID(user.ID)
			require.NoError(t, err)

			teamIDs := make([]portainer.TeamID, 0, len(memberships))
			for _, m := range memberships {
				teamIDs = append(teamIDs, m.TeamID)

				if slices.Contains(tt.initial, m.TeamID) {
					require.Equal(t, portainer.TeamLeader, m.Role)
				} else {
					require.Equal(t, portainer.TeamMember, m.Role)
				}
			}
			require.ElementsMatch(t, tt.expected, teamIDs)
		})
	}
}

type failingMembershipStore struct {
	dataservices.DataStore
	service failingMembershipService
}

func (s failingMembershipStore) TeamMembership() dataservices.TeamMembershipService {
	s.service.TeamMembershipService = s.DataStore.TeamMembership()

	return s.service
}

type failingMembershipService struct {
	dataservices.TeamMembershipService
	readErr, createErr, deleteErr error
}

func (s failingMembershipService) TeamMembershipsByUserID(userID portainer.UserID) ([]portainer.TeamMembership, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}

	return s.TeamMembershipService.TeamMembershipsByUserID(userID)
}

func (s failingMembershipService) Create(membership *portainer.TeamMembership) error {
	if s.createErr != nil {
		return s.createErr
	}

	return s.TeamMembershipService.Create(membership)
}

func (s failingMembershipService) Delete(id portainer.TeamMembershipID) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}

	return s.TeamMembershipService.Delete(id)
}

func TestValidateOAuth_TeamSyncFailure(t *testing.T) {
	t.Parallel()

	const (
		removedTeam portainer.TeamID = 1
		addedTeam   portainer.TeamID = 2
	)

	syncErr := errors.New("database error")

	for _, tc := range []struct {
		name    string
		service failingMembershipService
		wantErr bool
	}{
		{name: "no failure"},
		{name: "a team cannot be removed", service: failingMembershipService{deleteErr: syncErr}, wantErr: true},
		{name: "the teams cannot be read", service: failingMembershipService{readErr: syncErr}, wantErr: true},
		{name: "a team cannot be added", service: failingMembershipService{createErr: syncErr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, dataStore := datastore.MustNewTestStore(t, true, false)

			settings, err := dataStore.Settings().Settings()
			require.NoError(t, err)
			settings.AuthenticationMethod = portainer.AuthenticationOAuth
			settings.OAuthSettings.OAuthAutoMapTeamMemberships = true
			settings.OAuthSettings.TeamMemberships = portainer.OAuthTeamMemberships{
				OAuthClaimName: "groups",
				OAuthClaimMappings: []portainer.OAuthClaimMapping{
					{ClaimValRegex: "admins", Team: removedTeam},
					{ClaimValRegex: "users", Team: addedTeam},
				},
			}
			require.NoError(t, dataStore.Settings().UpdateSettings(settings))

			user := &portainer.User{Username: "user", Role: portainer.StandardUserRole}
			require.NoError(t, dataStore.User().Create(user))
			require.NoError(t, dataStore.TeamMembership().Create(&portainer.TeamMembership{UserID: user.ID, TeamID: removedTeam, Role: portainer.TeamMember}))

			jwtService, err := jwt.NewService("1h", dataStore)
			require.NoError(t, err)

			handler := &Handler{
				DataStore:    failingMembershipStore{DataStore: dataStore, service: tc.service},
				OAuthService: stubOAuthService{username: user.Username, claims: map[string]any{"groups": []any{"users"}}},
				JWTService:   jwtService,
			}

			rr := httptest.NewRecorder()
			handlerErr := handler.validateOAuth(rr, httptest.NewRequest(http.MethodPost, "/auth/oauth/validate", strings.NewReader(`{"Code":"code"}`)))

			if tc.wantErr {
				require.NotNil(t, handlerErr)
				require.Equal(t, http.StatusInternalServerError, handlerErr.StatusCode)
				require.ErrorIs(t, handlerErr.Err, syncErr)
				require.Empty(t, rr.Header().Values("Set-Cookie"))
				require.Empty(t, rr.Body.String())

				return
			}

			require.Nil(t, handlerErr)
			require.Contains(t, rr.Body.String(), "jwt")
		})
	}
}
