package security

import (
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/pkg/authorization"
	"github.com/portainer/portainer/pkg/libhttp/request"
)

var (
	// Docker GET operations that read a container's file system or stream into it. A route prefix
	// matched without a trailing slash can absorb the separator before "containers":
	// /{id}/dockercontainers/{name}/export
	containerContentPath = regexp.MustCompile(`containers/.+/(export|archive|attach/ws)$`)

	// Agent GET operation that downloads a file from a volume: /browse/get, /v1/browse/{volume}/get
	volumeContentPath = regexp.MustCompile(`browse/(.+/)?get$`)

	// Kubernetes API calls that use POST but only report the caller's own permissions
	kubernetesSelfReviewPath = regexp.MustCompile(`^/\d+/kubernetes/apis/(authorization\.k8s\.io/v1/(selfsubjectaccessreviews|selfsubjectrulesreviews)|authentication\.k8s\.io/v1/selfsubjectreviews)$`)

	methodOverrideHeaders = []string{"x-http-method-override", "x-http-method", "x-method-override"}
)

// IsEndpointReadOnly reports whether the user's role on the environment only allows read
// operations. It does not know about Portainer administrators: callers must exclude them.
func IsEndpointReadOnly(userID portainer.UserID, memberships []portainer.TeamMembership, endpoint *portainer.Endpoint, group *portainer.EndpointGroup) bool {
	return authorization.IsRestricted(authorization.ResolveEffectiveAccess(userID, endpoint, group, memberships))
}

// isReadOnlyRequest reports whether a request to an environment is known to only read from it.
// The path is the one routers see, without the /api or /api/endpoints prefix.
func isReadOnlyRequest(r *http.Request) bool {
	if hasAmbiguousPath(r) || hasMethodOverride(r) {
		return false
	}

	urlPath := strings.ToLower(strings.TrimSuffix(r.URL.Path, "/"))

	// Interactive sessions are opened with GET
	if len(r.Header.Values("Upgrade")) > 0 || urlPath == "/websocket" || strings.HasPrefix(urlPath, "/websocket/") {
		return false
	}

	if isKubernetesWorkloadAccess(urlPath) {
		return false
	}

	switch r.Method {
	case http.MethodGet:
		return !containerContentPath.MatchString(urlPath) && !volumeContentPath.MatchString(urlPath)
	case http.MethodHead, http.MethodOptions:
		return true
	case http.MethodPost:
		return kubernetesSelfReviewPath.MatchString(r.URL.Path)
	}

	return false
}

// hasAmbiguousPath reports whether the environment could read the path differently than Portainer:
// dot segments, repeated slashes, encoded separators, an escape left after decoding once, path
// parameters or control characters.
func hasAmbiguousPath(r *http.Request) bool {
	cleaned := path.Clean(r.URL.Path)
	if r.URL.Path != cleaned && r.URL.Path != cleaned+"/" {
		return true
	}

	return strings.ContainsAny(r.URL.Path, "%;") || strings.ContainsFunc(r.URL.Path, unicode.IsControl) || request.ContainsEncodedSeparator(r.URL.EscapedPath())
}

// Some servers normalize underscores in header names to dashes
func hasMethodOverride(r *http.Request) bool {
	for name := range r.Header {
		if slices.Contains(methodOverrideHeaders, strings.ReplaceAll(strings.ToLower(name), "_", "-")) {
			return true
		}
	}

	return false
}
