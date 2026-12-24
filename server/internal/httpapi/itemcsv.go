package httpapi

import (
	"errors"
	"io"
	"net/http"

	"github.com/team6083/procurement-hub/server/internal/csvio"
	"github.com/team6083/procurement-hub/server/internal/service"
)

const (
	maxImportBytes = 5 << 20
	// multipartOverhead leaves room for the multipart headers around a file of the maximum size.
	multipartOverhead = 64 << 10
)

func payloadTooLarge(msg string) *APIError {
	return NewError(http.StatusRequestEntityTooLarge, "payload_too_large", msg)
}

func serveCSV(w http.ResponseWriter, r *http.Request, f *csvio.File, err error) {
	if err == nil {
		err = f.Serve(w)
	}
	if err != nil {
		fail(w, r, err)
	}
}

// uploadedFile reads the multipart part "file".
func uploadedFile(w http.ResponseWriter, r *http.Request) ([]byte, *APIError) {
	raiseBodyLimit(w, r, maxImportBytes+multipartOverhead)
	bad := func(err error) *APIError {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return payloadTooLarge("The file is larger than 5 MB.")
		}
		return NewError(http.StatusBadRequest, "invalid_request", "Malformed multipart body.")
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, NewError(http.StatusBadRequest, "invalid_request", "A multipart/form-data body is required.")
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, invalidFields(service.FieldError{Field: "file", Code: service.CodeRequired, Message: "A CSV file is required."})
		}
		if err != nil {
			return nil, bad(err)
		}
		if p.FormName() != "file" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(p, maxImportBytes+1))
		if err != nil {
			return nil, bad(err)
		}
		if len(data) > maxImportBytes {
			return nil, payloadTooLarge("The file is larger than 5 MB.")
		}
		return data, nil
	}
}

func (a *BatchesAPI) importItems(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	dryRun := false
	switch r.URL.Query().Get("dryRun") {
	case "", "false":
	case "true":
		dryRun = true
	default:
		fail(w, r, service.Invalid("dryRun", "must be true or false"))
		return
	}
	data, e := uploadedFile(w, r)
	if e != nil {
		WriteError(w, e)
		return
	}
	res, err := a.Items.Import(r.Context(), CallerFrom(r.Context()).Actor, id, data, dryRun)
	switch {
	case errors.Is(err, service.ErrImportTooLarge):
		WriteError(w, payloadTooLarge("The file has more than 1000 items."))
	case err != nil:
		fail(w, r, err)
	case dryRun:
		WriteJSON(w, http.StatusOK, res)
	default:
		WriteJSON(w, http.StatusCreated, res)
	}
}

func (a *BatchesAPI) importTemplate(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	f, err := a.Items.ImportTemplate(r.Context(), CallerFrom(r.Context()).Actor, id)
	serveCSV(w, r, f, err)
}

func (a *BatchesAPI) exportItems(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	f, err := a.Items.Export(r.Context(), CallerFrom(r.Context()).Actor, id)
	serveCSV(w, r, f, err)
}
