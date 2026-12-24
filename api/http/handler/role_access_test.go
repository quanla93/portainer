package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	dockerdomain "github.com/portainer/portainer/api/docker"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/exec/exectest"
	"github.com/portainer/portainer/api/http/handler/docker"
	"github.com/portainer/portainer/api/http/handler/endpointproxy"
	"github.com/portainer/portainer/api/http/handler/endpoints"
	"github.com/portainer/portainer/api/http/handler/helm"
	kubehandler "github.com/portainer/portainer/api/http/handler/kubernetes"
	"github.com/portainer/portainer/api/http/handler/registries"
	"github.com/portainer/portainer/api/http/handler/resourcecontrols"
	"github.com/portainer/portainer/api/http/handler/stacks"
	"github.com/portainer/portainer/api/http/handler/websocket"
	"github.com/portainer/portainer/api/http/proxy"
	kubeproxy "github.com/portainer/portainer/api/http/proxy/factory/kubernetes"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/jwt"
	"github.com/portainer/portainer/api/kubernetes"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/api/stacks/stackutils"
	"github.com/portainer/portainer/pkg/fips"
	helmtest "github.com/portainer/portainer/pkg/libhelm/test"

	"github.com/stretchr/testify/require"
)

const (
	roleDockerID      portainer.EndpointID = 1
	roleKubeID        portainer.EndpointID = 2
	roleWritableID    portainer.EndpointID = 3
	roleStoppedStack  portainer.StackID    = 1
	roleWritableStack portainer.StackID    = 3
	roleKubeStack     portainer.StackID    = 4
)

type roleFixture struct {
	handler    *Handler
	store      *datastore.Store
	user       *portainer.User
	jwt        *jwt.Service
	apiKeys    apikey.APIKeyService
	dockerHits atomic.Int32
}

// newRoleFixture serves the real handlers behind the real dispatcher and bouncer, so each request
// carries the path its handler receives in production. The user holds roleID on the first two
// environments and is a standard user on the third.
func newRoleFixture(t *testing.T, roleID portainer.RoleID) *roleFixture {
	t.Helper()
	fips.InitFIPS(false)

	f := &roleFixture{}

	dockerAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.dockerHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Version":"test"}`))
	}))
	t.Cleanup(dockerAPI.Close)

	_, store := datastore.MustNewTestStore(t, true, true)
	f.store = store

	require.NoError(t, store.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))
	f.user = &portainer.User{Username: "alice", Role: portainer.StandardUserRole}
	require.NoError(t, store.User().Create(f.user))

	policies := portainer.UserAccessPolicies{f.user.ID: {RoleID: roleID}}
	settings := portainer.EndpointSecuritySettings{AllowStackManagementForRegularUsers: true}
	dockerURL := strings.Replace(dockerAPI.URL, "http://", "tcp://", 1)

	require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		for _, endpoint := range []*portainer.Endpoint{
			{ID: roleDockerID, GroupID: 1, Name: "docker", Type: portainer.DockerEnvironment, URL: dockerURL, UserAccessPolicies: policies, SecuritySettings: settings},
			{ID: roleKubeID, GroupID: 1, Name: "kube", Type: portainer.KubernetesLocalEnvironment, UserAccessPolicies: policies},
			{ID: roleWritableID, GroupID: 1, Name: "writable", Type: portainer.DockerEnvironment, URL: dockerURL, UserAccessPolicies: portainer.UserAccessPolicies{f.user.ID: {RoleID: 3}}, SecuritySettings: settings},
		} {
			if err := tx.Endpoint().Create(endpoint); err != nil {
				return err
			}
		}

		for _, stack := range []*portainer.Stack{
			{ID: roleStoppedStack, Name: "stopped", EndpointID: roleDockerID, Type: portainer.DockerComposeStack, Status: portainer.StackStatusInactive, AutoUpdate: &portainer.AutoUpdateSettings{Webhook: "secret-hook"}},
			{ID: roleWritableStack, Name: "writable", EndpointID: roleWritableID, Type: portainer.DockerComposeStack, Status: portainer.StackStatusInactive, AutoUpdate: &portainer.AutoUpdateSettings{Webhook: "writable-hook"}},
			{ID: roleKubeStack, Name: "kubestack", EndpointID: roleKubeID, Type: portainer.KubernetesStack, Namespace: "default"},
		} {
			if err := tx.Stack().Create(stack); err != nil {
				return err
			}

			if stack.Type == portainer.KubernetesStack {
				continue
			}

			resourceControl := authorization.NewPrivateResourceControl(stackutils.ResourceControlID(stack.EndpointID, stack.Name), portainer.StackResourceControl, f.user.ID)
			if err := tx.ResourceControl().Create(resourceControl); err != nil {
				return err
			}
		}

		return tx.Registry().Create(&portainer.Registry{ID: 1, Name: "registry", RegistryAccesses: portainer.RegistryAccesses{roleDockerID: {UserAccessPolicies: policies}}})
	}))

	var err error
	f.jwt, err = jwt.NewService("1h", store)
	require.NoError(t, err)
	f.apiKeys = apikey.NewAPIKeyService(store.APIKeyRepository(), store.User())

	bouncer := security.NewRequestBouncer(t.Context(), store, f.jwt, f.apiKeys)
	dockerFactory := dockerclient.NewClientFactory(nil, nil)
	kubeFactory, err := cli.NewClientFactory(nil, nil, store, "instance", ":9443", "1h")
	require.NoError(t, err)
	tokenCache := kubeproxy.NewTokenCacheManager()
	clusterAccess := kubernetes.NewKubeClusterAccessService("", ":9443", "")
	authorizationService := authorization.NewService(store)

	proxyHandler := endpointproxy.NewHandler(bouncer)
	proxyHandler.DataStore = store
	proxyHandler.ProxyManager = proxy.NewManager(kubeFactory)
	proxyHandler.ProxyManager.NewProxyFactory(store, nil, nil, dockerFactory, kubeFactory, tokenCache, nil, nil, f.jwt)

	stackHandler := stacks.NewHandler(bouncer, nil)
	stackHandler.DataStore = store

	websocketHandler := websocket.NewHandler(tokenCache, bouncer)
	websocketHandler.DataStore = store
	websocketHandler.DockerClientFactory = dockerFactory
	websocketHandler.KubernetesClientFactory = kubeFactory

	endpointHandler := endpoints.NewHandler(bouncer)
	endpointHandler.DataStore = store

	registryHandler := registries.NewHandler(bouncer)
	registryHandler.DataStore = store

	resourceControlHandler := resourcecontrols.NewHandler(bouncer)
	resourceControlHandler.DataStore = store

	f.handler = &Handler{
		DockerHandler:          docker.NewHandler(bouncer, authorizationService, store, dockerFactory, dockerdomain.NewContainerService(dockerFactory, store)),
		EndpointHandler:        endpointHandler,
		EndpointHelmHandler:    helm.NewHandler(bouncer, store, f.jwt, exectest.NewKubernetesDeployer(), helmtest.NewMockHelmPackageManager(), clusterAccess),
		EndpointProxyHandler:   proxyHandler,
		KubernetesHandler:      kubehandler.NewHandler(bouncer, authorizationService, store, f.jwt, clusterAccess, kubeFactory, nil),
		RegistryHandler:        registryHandler,
		ResourceControlHandler: resourceControlHandler,
		StackHandler:           stackHandler,
		WebSocketHandler:       websocketHandler,
	}

	return f
}

func (f *roleFixture) session(t *testing.T) string {
	t.Helper()

	token, _, err := f.jwt.GenerateToken(&portainer.TokenData{ID: f.user.ID, Username: f.user.Username, Role: f.user.Role})
	require.NoError(t, err)

	return "Bearer " + token
}

func (f *roleFixture) serve(t *testing.T, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Authorization", f.session(t))
	for name, value := range headers {
		r.Header.Del("Authorization")
		r.Header.Set(name, value)
	}

	rr := httptest.NewRecorder()
	f.handler.ServeHTTP(rr, r)

	return rr
}

func TestRoleAccess_WritesAreForbiddenOnEveryEntryPoint(t *testing.T) {
	const (
		dockerProxy = "/api/endpoints/1/docker"
		kubeProxy   = "/api/endpoints/2/kubernetes"
		pod         = kubeProxy + "/api/v1/namespaces/default/pods/web"
		execID      = "0123456789abcdef"
	)

	writes := []struct {
		name   string
		method string
		target string
		body   string
		// writers reach a dependency this fixture does not provide
		restrictedOnly bool
	}{
		{name: "docker create", method: "POST", target: dockerProxy + "/containers/create", body: "{}"},
		{name: "docker versioned start", method: "POST", target: dockerProxy + "/v1.47/containers/web/start", restrictedOnly: true},
		{name: "docker delete", method: "DELETE", target: dockerProxy + "/containers/web", restrictedOnly: true},
		{name: "docker export", method: "GET", target: dockerProxy + "/containers/web/export", restrictedOnly: true},
		{name: "docker absorbed separator", method: "GET", target: "/api/endpoints/1/dockercontainers/docker/export", restrictedOnly: true},
		{name: "docker encoded export", method: "GET", target: dockerProxy + "/containers/web/%65xport", restrictedOnly: true},
		{name: "docker encoded separator", method: "GET", target: dockerProxy + "/containers/web%2Fexport", restrictedOnly: true},
		{name: "docker twice encoded separator", method: "GET", target: dockerProxy + "/containers/web%252Fexport", restrictedOnly: true},
		{name: "agent docker", method: "POST", target: "/api/endpoints/1/agent/docker/containers/create", body: "{}"},
		{name: "agent host", method: "POST", target: "/api/endpoints/1/agent/host/info"},
		{name: "azure", method: "PUT", target: "/api/endpoints/1/azure/subscriptions/1"},
		{name: "kubernetes create", method: "POST", target: kubeProxy + "/api/v1/namespaces/default/pods"},
		{name: "kubernetes patch", method: "PATCH", target: pod},
		{name: "kubernetes delete", method: "DELETE", target: pod},
		{name: "kubernetes pod exec", method: "GET", target: pod + "/exec?command=sh"},
		{name: "kubernetes encoded pod exec", method: "GET", target: pod + "%2Fexec?command=sh"},
		{name: "kubernetes agent path", method: "DELETE", target: "/api/endpoints/2/agent/kubernetes/api/v1/namespaces/default/pods/web"},
		{name: "kubernetes jobs delete", method: "POST", target: "/api/kubernetes/2/jobs/delete", body: "{}", restrictedOnly: true},
		{name: "helm install", method: "POST", target: kubeProxy + "/helm", body: "{}"},
		{name: "helm delete", method: "DELETE", target: kubeProxy + "/helm/web"},
		{name: "helm rollback", method: "POST", target: kubeProxy + "/helm/web/rollback"},
		{name: "container recreate", method: "POST", target: "/api/docker/1/containers/web/recreate", body: "{}", restrictedOnly: true},
		{name: "force update service", method: "PUT", target: "/api/endpoints/1/forceupdateservice", body: `{"ServiceID":"web"}`, restrictedOnly: true},
		{name: "stack create", method: "POST", target: "/api/stacks/create/standalone/string?endpointId=1", body: "{}"},
		{name: "stack update", method: "PUT", target: "/api/stacks/1?endpointId=1", body: "{}", restrictedOnly: true},
		{name: "stack start", method: "POST", target: "/api/stacks/1/start?endpointId=1", restrictedOnly: true},
		{name: "stack stop", method: "POST", target: "/api/stacks/1/stop?endpointId=1"},
		{name: "stack migrate", method: "POST", target: "/api/stacks/1/migrate?endpointId=1", body: `{"EndpointID":3}`, restrictedOnly: true},
		{name: "stack migrate to a read-only environment", method: "POST", target: "/api/stacks/3/migrate?endpointId=3", body: `{"EndpointID":1}`, restrictedOnly: true},
		{name: "stack delete", method: "DELETE", target: "/api/stacks/1?endpointId=1", restrictedOnly: true},
		{name: "kubernetes stack delete by name", method: "DELETE", target: "/api/stacks/name/kubestack?endpointId=2&namespace=default", restrictedOnly: true},
		{name: "stack resource control", method: "PUT", target: "/api/resource_controls/1", body: `{"Public":true}`},
		{name: "websocket exec", method: "GET", target: "/api/websocket/exec?endpointId=1&id=" + execID},
		{name: "websocket attach", method: "GET", target: "/api/websocket/attach?endpointId=1&id=" + execID, restrictedOnly: true},
		{name: "websocket pod", method: "GET", target: "/api/websocket/pod?endpointId=2&namespace=default&podName=web&containerName=web&command=sh", restrictedOnly: true},
		{name: "websocket kubectl shell", method: "GET", target: "/api/websocket/kubernetes-shell?endpointId=2", restrictedOnly: true},
	}

	const roleReadOnly = "role on this environment only allows read operations"

	for _, roleID := range []portainer.RoleID{2, 4, 5, 99} {
		f := newRoleFixture(t, roleID)

		for _, tc := range writes {
			rr := f.serve(t, tc.method, tc.target, tc.body, nil)
			require.Equal(t, http.StatusForbidden, rr.Code, "role %d: %s: %s", roleID, tc.name, rr.Body)
			require.Contains(t, rr.Body.String(), roleReadOnly, "role %d: %s", roleID, tc.name)
		}

		require.Zero(t, f.dockerHits.Load(), "role %d: a denied request reached Docker", roleID)
	}

	for _, roleID := range []portainer.RoleID{0, 1, 3} {
		f := newRoleFixture(t, roleID)

		for _, tc := range writes {
			if tc.restrictedOnly {
				continue
			}

			rr := f.serve(t, tc.method, tc.target, tc.body, nil)
			require.NotContains(t, rr.Body.String(), roleReadOnly, "role %d: %s", roleID, tc.name)
		}
	}
}

func TestRoleAccess_ReadsPass(t *testing.T) {
	for _, roleID := range []portainer.RoleID{0, 1, 2, 3, 4, 5, 99} {
		f := newRoleFixture(t, roleID)

		rr := f.serve(t, "GET", "/api/endpoints/1/docker/version", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body)
		require.JSONEq(t, `{"Version":"test"}`, rr.Body.String())
		require.Positive(t, f.dockerHits.Load())

		rr = f.serve(t, "GET", "/api/endpoints/2/kubernetes/helm", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body)

		rr = f.serve(t, "GET", "/api/registries/1?endpointId=1", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body)

		rr = f.serve(t, "GET", "/api/endpoints/1/registries", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body)

		// The role lets these through to the Kubernetes proxy, which cannot be created outside a cluster
		for _, target := range [][2]string{
			{"GET", "/api/endpoints/2/kubernetes/api/v1/namespaces/default/pods"},
			{"POST", "/api/endpoints/2/kubernetes/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"},
		} {
			rr = f.serve(t, target[0], target[1], "", nil)
			require.Equal(t, http.StatusInternalServerError, rr.Code, rr.Body)
			require.Contains(t, rr.Body.String(), "Unable to create proxy")
		}
	}
}

// Routers redirect an unclean path to its clean form, which is then checked on its own
func TestRoleAccess_UncleanPathNeverReachesTheEnvironment(t *testing.T) {
	f := newRoleFixture(t, 4)

	for _, target := range []string{
		"/api/endpoints/1/docker/info/../containers/web/export",
		"/api/endpoints/1/docker/info/%2e%2e/containers/web/export",
		"/api/endpoints/1/docker/info%2F..%2Fcontainers/web/export",
		"/api/endpoints/1/docker//containers/web/export",
	} {
		rr := f.serve(t, "GET", target, "", nil)
		require.Contains(t, []int{http.StatusMovedPermanently, http.StatusForbidden}, rr.Code, target)
	}

	require.Zero(t, f.dockerHits.Load())
}

func TestRoleAccess_PodExecWithEveryTokenKind(t *testing.T) {
	const target = "/api/endpoints/2/kubernetes/api/v1/namespaces/default/pods/web/exec"

	for _, tc := range []struct {
		roleID portainer.RoleID
		want   int
	}{
		{roleID: 3, want: http.StatusInternalServerError},
		{roleID: 4, want: http.StatusForbidden},
	} {
		f := newRoleFixture(t, tc.roleID)

		apiKey, _, err := f.apiKeys.GenerateApiKey(*f.user, "test")
		require.NoError(t, err)

		kubeconfig, err := f.jwt.GenerateTokenForKubeconfig(&portainer.TokenData{ID: f.user.ID, Username: f.user.Username, Role: f.user.Role}, roleKubeID)
		require.NoError(t, err)

		require.Equal(t, tc.want, f.serve(t, "GET", target, "", map[string]string{portainer.APIKeyHeader: apiKey}).Code)
		require.Equal(t, tc.want, f.serve(t, "GET", target, "", map[string]string{"Authorization": "Bearer " + kubeconfig}).Code)
	}
}

func TestRoleAccess_DeniedHeadersReturnForbidden(t *testing.T) {
	f := newRoleFixture(t, 4)

	for _, target := range []string{
		"/api/registries/1?endpointId=1",
		"/api/endpoints/1/registries",
		"/api/endpoints/1/azure/subscriptions",
	} {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set("Authorization", f.session(t))
		r.Header.Set("X-HTTP-Method-Override", http.MethodDelete)

		rr := httptest.NewRecorder()
		f.handler.ServeHTTP(rr, r)
		require.Equal(t, http.StatusForbidden, rr.Code, "%s: %s", target, rr.Body)
	}
}

func TestRoleAccess_StackWebhookIsHiddenFromReadOnlyRoles(t *testing.T) {
	for _, roleID := range []portainer.RoleID{0, 1, 2, 3, 4, 5, 99} {
		f := newRoleFixture(t, roleID)
		restricted := roleID != 0 && roleID != 1 && roleID != 3

		for _, target := range []string{"/api/stacks/1", "/api/stacks"} {
			rr := f.serve(t, "GET", target, "", nil)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body)
			require.Equal(t, !restricted, strings.Contains(rr.Body.String(), "secret-hook"), "role %d: %s", roleID, target)
		}

		// The role on another environment does not matter
		require.Contains(t, f.serve(t, "GET", "/api/stacks/3", "", nil).Body.String(), "writable-hook")
		require.Contains(t, f.serve(t, "GET", "/api/stacks", "", nil).Body.String(), "writable-hook")
	}
}
