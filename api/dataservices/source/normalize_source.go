package source

import (
	portainer "github.com/portainer/portainer/api"
	gittypes "github.com/portainer/portainer/api/git/types"
)

type normalizedGitSource struct {
	url           string
	username      string
	password      string
	tlsSkipVerify bool
}

func (a *normalizedGitSource) Equal(b *normalizedGitSource) bool {
	return a != nil && b != nil &&
		a.url == b.url &&
		a.username == b.username &&
		a.password == b.password &&
		a.tlsSkipVerify == b.tlsSkipVerify
}

// normalize git source to a lighter object used to compare sources together
func normalizeGitSource(src *portainer.Source) (*normalizedGitSource, error) {
	if src == nil || src.Type != portainer.SourceTypeGit || src.Git == nil {
		return nil, ErrInvalidSource
	}

	url, err := gittypes.NormalizeURL(gittypes.SanitizeURL(src.Git.URL))
	if err != nil {
		return nil, err
	}

	username, password := "", ""
	if src.Git.Authentication != nil {
		username = src.Git.Authentication.Username
		password = src.Git.Authentication.Password
	}

	return &normalizedGitSource{
		url:           url,
		username:      username,
		password:      password,
		tlsSkipVerify: src.Git.TLSSkipVerify,
	}, nil
}

// SameGitConnection reports whether both configurations reach the same repository with the same
// credentials and TLS setting
func SameGitConnection(a, b *gittypes.GitSource) bool {
	normalizedA, err := normalizeGitSource(&portainer.Source{Type: portainer.SourceTypeGit, Git: a})
	if err != nil {
		return false
	}

	normalizedB, err := normalizeGitSource(&portainer.Source{Type: portainer.SourceTypeGit, Git: b})
	if err != nil {
		return false
	}

	return normalizedA.Equal(normalizedB)
}

// CheckStoredPasswordReuse returns ErrPasswordRequired when the password stored for a connection
// would be used with another URL, or with TLS verification newly turned off. Callers skip the check
// when the request supplies a password.
func CheckStoredPasswordReuse(stored, updated *gittypes.GitSource) error {
	if stored == nil || stored.Authentication == nil || stored.Authentication.Password == "" ||
		updated == nil || updated.Authentication == nil {
		return nil
	}

	if updated.TLSSkipVerify && !stored.TLSSkipVerify {
		return ErrPasswordRequired
	}

	storedURL, err := gittypes.NormalizeURL(gittypes.SanitizeURL(stored.URL))
	if err != nil {
		return ErrPasswordRequired
	}

	updatedURL, err := gittypes.NormalizeURL(gittypes.SanitizeURL(updated.URL))
	if err != nil || storedURL != updatedURL {
		return ErrPasswordRequired
	}

	return nil
}
