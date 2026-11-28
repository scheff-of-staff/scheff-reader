package llm

import "errors"

// unavailableError marks a failure where the model never answered: no
// connection, a timeout, HTTP 408/429/5xx, or no endpoint configured.
// Trying again later may succeed, so a caller that can retry (the
// newsletter endpoint, via scheff-intake) shouldn't record it. A model
// that answered badly (another 4xx, unreadable JSON) is not one.
type unavailableError struct{ err error }

func (e unavailableError) Error() string     { return e.err.Error() }
func (e unavailableError) Unwrap() error     { return e.err }
func (e unavailableError) Unavailable() bool { return true }

// IsUnavailable reports whether err (or one it wraps) says the model
// was unavailable, by the Unavailable() bool method the client's
// outage errors carry.
func IsUnavailable(err error) bool {
	var u interface{ Unavailable() bool }
	return errors.As(err, &u) && u.Unavailable()
}

func retryableStatus(code int) bool {
	return code == 408 || code == 429 || code >= 500
}
