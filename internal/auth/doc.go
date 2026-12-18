// Package auth owns users, roles, sessions, API tokens and login rate
// limiting (FR-60–65; arch §10). It knows who a request comes from; what
// that user may do is decided in internal/service, and the CSRF check, which
// needs the request's headers, is in internal/httpapi.
//
// Users, sessions and tokens are kept in memory, so authenticating a request
// costs no database query. Secrets are stored only as hashes.
package auth
