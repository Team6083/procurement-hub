package service

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Sentinel business errors; httpapi maps them to status codes.
var (
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict")
)

// ItemVersionResult is the outcome of one decision's version check in a batch write.
type ItemVersionResult struct {
	ItemID string `json:"itemId"`
	Stale  bool   `json:"stale"`
}

// StaleItemsError reports that at least one item of a batch write changed after its version was read; nothing was written.
type StaleItemsError struct{ Items []ItemVersionResult }

func (e *StaleItemsError) Error() string { return "version conflict" }

// RuleError is a business-rule violation (HTTP 422) with a stable code.
type RuleError struct {
	Code    string
	Message string
	// Details is extra machine-readable data for the error body (may be nil).
	Details map[string]any
}

func (e *RuleError) Error() string { return e.Code + ": " + e.Message }

func Rule(code, format string, a ...any) *RuleError {
	return &RuleError{Code: code, Message: fmt.Sprintf(format, a...)}
}

// Field error codes shared with the API contract (`FieldError.code`).
const (
	CodeRequired              = "required"
	CodeInvalid               = "invalid"
	CodeTooLong               = "too_long"
	CodeTooShort              = "too_short"
	CodeOutOfRange            = "out_of_range"
	CodeSurroundingWhitespace = "surrounding_whitespace"
	CodeNotFound              = "not_found"
	CodeDuplicate             = "duplicate"
	CodeUnknownField          = "unknown_field"
)

// FieldError is one invalid input value: Field is a JSON path (`items[2].name`), Message an English fallback.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ValidationError is an input validation failure (HTTP 400) with per-field errors.
type ValidationError struct{ Fields []FieldError }

func (e *ValidationError) Error() string { return fmt.Sprintf("validation failed: %v", e.Fields) }

// Invalid reports one invalid field; the code is derived from the message (see fieldCode).
func Invalid(field, msg string) *ValidationError {
	return InvalidCode(field, fieldCode(msg), msg)
}

// InvalidCode reports one invalid field with an explicit code.
func InvalidCode(field, code, msg string) *ValidationError {
	return &ValidationError{Fields: []FieldError{{Field: field, Code: code, Message: msg}}}
}

// validationFromMap turns field → message pairs into a ValidationError, ordered by field.
func validationFromMap(errs map[string]string) *ValidationError {
	e := &ValidationError{}
	for f, msg := range errs {
		e.Fields = append(e.Fields, FieldError{Field: f, Code: fieldCode(msg), Message: msg})
	}
	sort.Slice(e.Fields, func(i, j int) bool { return e.Fields[i].Field < e.Fields[j].Field })
	return e
}

// InvalidText reports a required text of at most max characters that failed the check: empty is `required`,
// anything else is `too_long`.
func InvalidText(field, v string, max int) *ValidationError {
	if strings.TrimSpace(v) == "" {
		return InvalidCode(field, CodeRequired, "required")
	}
	return InvalidCode(field, CodeTooLong, "at most "+strconv.Itoa(max)+" characters")
}

// fieldCode maps a validation message to the closest shared code; `invalid` when nothing fits.
func fieldCode(msg string) string {
	m := strings.ToLower(msg)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(m, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("between ") && has(" are required"):
		return CodeOutOfRange
	case m == "required" || strings.HasPrefix(m, "required;") || has(" is required", "needs a name"):
		return CodeRequired
	case has("fractional"):
		return CodeInvalid
	case has("not found", "unknown"):
		return CodeNotFound
	case has("at least 2 characters"):
		return CodeTooShort
	case has("characters", "too long"):
		return CodeTooLong
	case has("at most", "at least", "between", "non-negative", "not be negative", "positive integer"):
		return CodeOutOfRange
	case has("duplicate", "appear once"):
		return CodeDuplicate
	}
	return CodeInvalid
}

// Blocker names one object that stops an undo.
type Blocker struct {
	Type  string
	ID    string
	Label string
	// ParentID is the vendor order a line-level blocker lives on; the API returns it as `parentId` on a blocker sample.
	ParentID string
}

// BlockedError is an undo refused because later actions depend on it (HTTP 409
// blocked_by_dependency).
type BlockedError struct{ Blockers []Blocker }

func (e *BlockedError) Error() string { return "blocked_by_dependency" }

func bsonNow() time.Time { return time.Now().UTC() }

func strconvItoa(i int) string { return strconv.Itoa(i) }

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
