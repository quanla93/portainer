package workflows

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/pkg/fips"
)

// ErrSourceSharedWithOthers is returned when a user updates a source that is also used by something they cannot change
var ErrSourceSharedWithOthers = fmt.Errorf("the source is used by a stack or a custom template that you cannot change: %w", source.ErrNotEnoughPermission)

// ErrSourceChanged is returned when a source no longer has the settings that were used to fetch its content
var ErrSourceChanged = errors.New("the source was changed or deleted during the operation, try again")

// CheckSourceUnchanged verifies that the source still has the URL, credentials and TLS setting of used.
// Call it in the transaction that stores a reference to a source whose content was fetched before.
func CheckSourceUnchanged(tx gitSourceStore, userContext source.UserContext, sourceID portainer.SourceID, used *gittypes.RepoConfig) error {
	src, err := tx.Source().Read(userContext, sourceID)
	if dataservices.IsErrObjectNotFound(err) {
		return ErrSourceChanged
	} else if err != nil {
		return fmt.Errorf("failed to read source %d: %w", sourceID, err)
	}

	if src.Git == nil {
		return ErrSourceChanged
	}

	usedSource := &gittypes.GitSource{URL: used.URL, Authentication: used.Authentication, TLSSkipVerify: used.TLSSkipVerify}
	if usedSource.TLSSkipVerify != src.Git.TLSSkipVerify && !fips.CanTLSSkipVerify() {
		// The setting has no effect in FIPS mode
		usedSource.TLSSkipVerify = src.Git.TLSSkipVerify
	}

	if !source.SameGitConnection(usedSource, src.Git) {
		return ErrSourceChanged
	}

	return nil
}

// CheckSourceUpdateAccess verifies that the user can change everything that uses the source, because
// a source update applies to all of it. Administrators always can. The artifacts matched by skip,
// which can be nil, are not checked: the caller has already authorized the user on them.
func CheckSourceUpdateAccess(tx dataservices.DataStoreTx, userContext source.UserContext, sourceID portainer.SourceID, skip func(portainer.Artifact) bool) error {
	if userContext.IsAdmin() {
		return nil
	}

	usesSource := func(a portainer.Artifact) bool {
		return slices.ContainsFunc(a.Files, func(f portainer.ArtifactFile) bool { return f.SourceID == sourceID })
	}

	wfs, err := tx.Workflow().ReadAll(func(wf portainer.Workflow) bool {
		return slices.ContainsFunc(wf.Artifacts, usesSource)
	})
	if err != nil {
		return fmt.Errorf("failed to read the workflows of source %d: %w", sourceID, err)
	}

	for _, wf := range wfs {
		for _, a := range wf.Artifacts {
			if !usesSource(a) || (skip != nil && skip(a)) {
				continue
			}

			if err := checkArtifactUpdateAccess(tx, userContext, a); err != nil {
				return err
			}
		}
	}

	templates, err := tx.CustomTemplate().ReadAll(func(t portainer.CustomTemplate) bool {
		return t.Artifact != nil && usesSource(*t.Artifact) && t.CreatedByUserID != userContext.ID()
	})
	if err != nil {
		return fmt.Errorf("failed to read the custom templates of source %d: %w", sourceID, err)
	}

	if len(templates) > 0 {
		return ErrSourceSharedWithOthers
	}

	return nil
}

func checkArtifactUpdateAccess(tx dataservices.DataStoreTx, userContext source.UserContext, a portainer.Artifact) error {
	if a.EdgeStackID != 0 {
		if _, err := tx.EdgeStack().EdgeStack(a.EdgeStackID); err == nil {
			return ErrSourceSharedWithOthers
		} else if !tx.IsErrObjectNotFound(err) {
			return fmt.Errorf("failed to read edge stack %d: %w", a.EdgeStackID, err)
		}
	}

	if a.StackID == 0 {
		return nil
	}

	stack, err := tx.Stack().Read(a.StackID)
	if tx.IsErrObjectNotFound(err) {
		// The stack is being created: its workflow is stored before the stack itself
		return ErrSourceSharedWithOthers
	} else if err != nil {
		return fmt.Errorf("failed to read stack %d: %w", a.StackID, err)
	}

	// Automatic updates deploy the stack as its author
	author, err := tx.User().UserByUsername(cmp.Or(stack.UpdatedBy, stack.CreatedBy))
	if tx.IsErrObjectNotFound(err) {
		return ErrSourceSharedWithOthers
	} else if err != nil {
		return fmt.Errorf("failed to read the author of stack %d: %w", stack.ID, err)
	}

	if author.ID != userContext.ID() {
		return ErrSourceSharedWithOthers
	}

	endpoint, err := tx.Endpoint().Endpoint(stack.EndpointID)
	if tx.IsErrObjectNotFound(err) {
		return ErrSourceSharedWithOthers
	} else if err != nil {
		return fmt.Errorf("failed to read the environment of stack %d: %w", stack.ID, err)
	}

	group, err := tx.EndpointGroup().Read(endpoint.GroupID)
	if tx.IsErrObjectNotFound(err) {
		return ErrSourceSharedWithOthers
	} else if err != nil {
		return fmt.Errorf("failed to read the environment group of stack %d: %w", stack.ID, err)
	}

	if security.IsEndpointReadOnly(userContext.ID(), userContext.TeamMemberships(), endpoint, group) {
		return ErrSourceSharedWithOthers
	}

	return nil
}
