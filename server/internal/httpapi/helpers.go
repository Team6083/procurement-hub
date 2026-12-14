package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/partbook"
	"github.com/team6083/procurement-hub/server/internal/service"
)

// decode reads a strict JSON body (unknown fields rejected).
func decode(r *http.Request, v any) *APIError {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return NewError(http.StatusRequestEntityTooLarge, "payload_too_large", "Request body too large.")
		}
		if errors.Is(err, io.EOF) {
			return NewError(http.StatusBadRequest, "invalid_request", "Request body is required.")
		}
		// encoding/json reports an unknown key as `json: unknown field "name"`; it gives no path, so the key name is the field.
		if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			if key, uerr := strconv.Unquote(name); uerr == nil {
				return invalidFields(service.FieldError{Field: key, Code: service.CodeUnknownField, Message: "Unknown field."})
			}
		}
		return NewError(http.StatusBadRequest, "invalid_request", "Malformed JSON body.")
	}
	return nil
}

// invalidFields is a 400 invalid_request carrying details.fields.
func invalidFields(fields ...service.FieldError) *APIError {
	e := NewError(http.StatusBadRequest, "invalid_request", "Validation failed.")
	e.Details = map[string]any{"fields": fields}
	return e
}

func versionConflict() *APIError {
	return NewError(http.StatusPreconditionFailed, "version_conflict", "The resource was modified by someone else.")
}

// ifMatch parses the If-Match header into a resource version. The comparison is strong, so exactly one quoted
// ETag (`"3"`) is accepted:
//   - missing or `*`: 428 if_match_required;
//   - a list, an unquoted value or any other malformed value: 400 invalid_request, field `If-Match`;
//   - a weak ETag (`W/"3"`) or a quoted value that is no version: 412 version_conflict (it can never match).
func ifMatch(r *http.Request) (int64, *APIError) {
	h := strings.TrimSpace(strings.Join(r.Header.Values("If-Match"), ","))
	if h == "" || h == "*" {
		return 0, NewError(http.StatusPreconditionRequired, "if_match_required", "If-Match header is required.")
	}
	bad := func(msg string) (int64, *APIError) {
		return 0, invalidFields(service.FieldError{Field: "If-Match", Code: service.CodeInvalid, Message: msg})
	}
	if strings.Contains(h, ",") {
		return bad("Send exactly one ETag.")
	}
	weak := strings.HasPrefix(h, "W/")
	tag := strings.TrimPrefix(h, "W/")
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' || strings.ContainsAny(tag[1:len(tag)-1], `"`) {
		return bad(`If-Match must be a quoted ETag such as "3".`)
	}
	v, err := strconv.ParseInt(tag[1:len(tag)-1], 10, 64)
	if weak || err != nil || v < 1 {
		return 0, versionConflict()
	}
	return v, nil
}

func setETag(w http.ResponseWriter, version int64) {
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, version))
}

func objectID(s string) (bson.ObjectID, *APIError) {
	id, err := bson.ObjectIDFromHex(s)
	if err != nil {
		return id, NewError(http.StatusNotFound, "not_found", "Resource not found.")
	}
	return id, nil
}

// fail maps service errors to the API error envelope.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	var (
		ve *service.ValidationError
		re *service.RuleError
		ae *APIError
		be *service.BlockedError
		se *service.StaleItemsError
	)
	switch {
	case errors.As(err, &se):
		e := versionConflict()
		e.Details = map[string]any{"items": se.Items}
		WriteError(w, e)
	case errors.As(err, &be):
		e := NewError(http.StatusConflict, "blocked_by_dependency", "Other records depend on this; undo them first.")
		e.Details = map[string]any{"blockers": groupBlockers(be.Blockers)}
		WriteError(w, e)
	case errors.As(err, &ae):
		WriteError(w, ae)
	case errors.As(err, &ve):
		WriteError(w, invalidFields(ve.Fields...))
	case errors.As(err, &re):
		status := http.StatusUnprocessableEntity
		if re.Code == "invalid_transition" || re.Code == "subgroup_name_conflict" {
			status = http.StatusConflict
		}
		e := NewError(status, re.Code, re.Message)
		if re.Details != nil {
			e.Details = re.Details
		}
		WriteError(w, e)
	case errors.Is(err, service.ErrPartbookDisabled):
		WriteError(w, NewError(http.StatusServiceUnavailable, "partbook_disabled", "The partbook integration is not enabled."))
	case errors.Is(err, partbook.ErrTimeout):
		WriteError(w, NewError(http.StatusGatewayTimeout, "upstream_timeout", "partbook took too long to answer."))
	case errors.Is(err, partbook.ErrUpstream):
		slog.WarnContext(r.Context(), "partbook upstream error", "error", err)
		WriteError(w, NewError(http.StatusServiceUnavailable, "upstream_unavailable", "partbook is unavailable."))
	case errors.Is(err, service.ErrForbidden):
		WriteError(w, NewError(http.StatusForbidden, "forbidden", "You are not allowed to do this."))
	case errors.Is(err, service.ErrNotFound):
		WriteError(w, NewError(http.StatusNotFound, "not_found", "Resource not found."))
	case errors.Is(err, service.ErrVersionConflict):
		WriteError(w, versionConflict())
	default:
		slog.ErrorContext(r.Context(), "unhandled error", "error", err)
		WriteError(w, NewError(http.StatusInternalServerError, "internal_error", "Internal error."))
	}
}

// blockerSamples is how many blocking objects of one type an error lists.
const blockerSamples = 5

type blockerSample struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	ParentID string `json:"parentId,omitempty"`
}

type blockerGroup struct {
	ObjectType string          `json:"objectType"`
	Count      int             `json:"count"`
	Sample     []blockerSample `json:"sample"`
}

// groupBlockers groups blockers by object type (in order of first appearance) with the first few as samples.
func groupBlockers(bs []service.Blocker) []blockerGroup {
	groups := []blockerGroup{}
	at := map[string]int{}
	for _, b := range bs {
		i, ok := at[b.Type]
		if !ok {
			i = len(groups)
			at[b.Type] = i
			groups = append(groups, blockerGroup{ObjectType: b.Type, Sample: []blockerSample{}})
		}
		g := &groups[i]
		g.Count++
		if len(g.Sample) < blockerSamples {
			g.Sample = append(g.Sample, blockerSample{ID: b.ID, Label: b.Label, ParentID: b.ParentID})
		}
	}
	return groups
}

// page is the cursor-paginated list envelope for lists that grow without
// bound: batches, audit timelines, notifications.
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

func newPage[T any](items []T, next *bson.ObjectID) page[T] {
	if items == nil {
		items = []T{}
	}
	p := page[T]{Items: items}
	if next != nil {
		c := next.Hex()
		p.NextCursor = &c
	}
	return p
}

// list is the envelope of naturally bounded lists: no limit, cursor or nextCursor.
type list[T any] struct {
	Items []T `json:"items"`
}

func wholeList[T any](items []T) list[T] {
	if items == nil {
		items = []T{}
	}
	return list[T]{Items: items}
}

const (
	defaultLimit = 50
	maxLimit     = 100
)

// parseLimit: default 50, values above 100 clamp to 100,
// non-numeric or < 1 is 400 invalid_request with details.fields.limit.
func parseLimit(r *http.Request) (int, *APIError) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, invalidFields(service.FieldError{Field: "limit", Code: service.CodeOutOfRange, Message: "must be a positive integer"})
	}
	if n > maxLimit {
		n = maxLimit
	}
	return n, nil
}

// parseCursor reads the optional ?cursor= (an opaque object id).
func parseCursor(r *http.Request) (bson.ObjectID, error) {
	v := r.URL.Query().Get("cursor")
	if v == "" {
		return bson.ObjectID{}, nil
	}
	id, err := bson.ObjectIDFromHex(v)
	if err != nil {
		return id, service.Invalid("cursor", "invalid cursor")
	}
	return id, nil
}
