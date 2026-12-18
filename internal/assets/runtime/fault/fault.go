// Package fault classifies application failures without importing HTTP types.
// Each kind keeps its meaning to the one transport boundary (EDGE): a missing
// record, a refused caller and a broken rule never collapse into one error.
package fault

import "errors"

type Kind string

const (
	Invalid         Kind = "invalid_input"
	NotFound        Kind = "not_found"
	Conflict        Kind = "conflict"
	Forbidden       Kind = "forbidden"
	Unauthenticated Kind = "unauthenticated"
	NotImplemented  Kind = "not_implemented"
	// RuleViolated is a well-formed request that a business rule refuses.
	RuleViolated Kind = "rule_violated"
	// Unavailable is a dependency or configuration the service cannot use now.
	Unavailable Kind = "unavailable"
	// Unsupported is a request body in a media type the service does not read.
	Unsupported Kind = "unsupported_media_type"
)

// FieldError names one invalid input field and why, in words safe for clients.
type FieldError struct {
	Field   string
	Message string
}

// Error.Message is safe for client display. Never put secrets or raw database
// errors here; wrap unexpected errors normally and the transport hides details.
type Error struct {
	Kind    Kind
	Message string
	Fields  []FieldError
}

func (e *Error) Error() string            { return string(e.Kind) + ": " + e.Message }
func New(kind Kind, message string) error { return &Error{Kind: kind, Message: message} }

// InvalidFields reports every invalid field at once, so one response names them all.
func InvalidFields(fields []FieldError) error {
	return &Error{Kind: Invalid, Message: "request has invalid fields", Fields: append([]FieldError(nil), fields...)}
}

var ErrNotImplemented = New(NotImplemented, "operation is not implemented")

func IsKind(err error, kind Kind) bool { var e *Error; return errors.As(err, &e) && e.Kind == kind }
