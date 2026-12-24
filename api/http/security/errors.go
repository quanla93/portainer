package security

import "errors"

var (
	ErrAuthorizationRequired = errors.New("Authorization required for this operation")
	ErrTokenScopeNotAllowed  = errors.New("the token scope is not allowed on this route")
	// ErrRoleReadOnly is returned when the user's role on the environment does not allow the request
	ErrRoleReadOnly = errors.New("the role on this environment only allows read operations")
)
