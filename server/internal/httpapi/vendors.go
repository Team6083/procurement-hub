package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/service"
)

// VendorsAPI serves the vendor list and the global reference rates.
type VendorsAPI struct{ Vendors *service.Vendors }

func (a *VendorsAPI) Mount(r chi.Router) {
	r.Get("/vendors", a.list)
	r.Post("/vendors", a.create)
	r.Post("/vendors/import-from-partbook", a.importFromPartbook)
	r.Post("/vendors/sync-partbook", a.syncPartbook)
	r.Put("/vendors/{id}", a.put)
	r.Get("/partbook/suppliers", a.partbookSuppliers)
	r.Get("/partbook/name-conflicts", a.partbookNameConflicts)
	r.Get("/reference-rates", a.listRates)
	r.Put("/reference-rates/{currency}", a.putRate)
	r.Delete("/reference-rates/{currency}", a.deleteRate)
}

type vendorReq struct {
	Name            string   `json:"name"`
	Aliases         []string `json:"aliases"`
	DefaultCurrency string   `json:"defaultCurrency"`
	Website         string   `json:"website"`
	Notes           string   `json:"notes"`
	Active          bool     `json:"active"`
	// PartbookCompanyID links the vendor on PUT; nil or null unlinks it.
	PartbookCompanyID *string `json:"partbookCompanyId"`
}

func (q vendorReq) input() service.VendorInput {
	in := service.VendorInput{Name: q.Name, Aliases: q.Aliases, DefaultCurrency: q.DefaultCurrency, Website: q.Website, Notes: q.Notes, Active: q.Active}
	if q.PartbookCompanyID != nil {
		in.PartbookCompanyID = *q.PartbookCompanyID
	}
	return in
}

func respondVendor(w http.ResponseWriter, r *http.Request, status int, v *domain.Vendor, err error) {
	if err != nil {
		fail(w, r, err)
		return
	}
	setETag(w, v.Version)
	WriteJSON(w, status, v)
}

func (a *VendorsAPI) list(w http.ResponseWriter, r *http.Request) {
	inc, _ := strconv.ParseBool(r.URL.Query().Get("includeInactive"))
	vs, err := a.Vendors.List(r.Context(), r.URL.Query().Get("q"), inc)
	if err != nil {
		fail(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, wholeList(vs))
}

func (a *VendorsAPI) create(w http.ResponseWriter, r *http.Request) {
	var req vendorReq
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	v, err := a.Vendors.Create(r.Context(), CallerFrom(r.Context()).Actor, req.input())
	respondVendor(w, r, http.StatusCreated, v, err)
}

func (a *VendorsAPI) put(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	ver, e := ifMatch(r)
	if e != nil {
		WriteError(w, e)
		return
	}
	var req vendorReq
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	v, err := a.Vendors.Replace(r.Context(), CallerFrom(r.Context()).Actor, id, ver, req.input())
	respondVendor(w, r, http.StatusOK, v, err)
}

func (a *VendorsAPI) listRates(w http.ResponseWriter, r *http.Request) {
	rs, err := a.Vendors.ListRates(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, wholeList(rs))
}

func (a *VendorsAPI) putRate(w http.ResponseWriter, r *http.Request) {
	// Create: If-None-Match: * (version 0). Replace: If-Match. Neither: 428.
	var ver int64
	if inm := strings.TrimSpace(strings.Join(r.Header.Values("If-None-Match"), ",")); len(r.Header.Values("If-None-Match")) > 0 {
		if inm != "*" || r.Header.Get("If-Match") != "" {
			msg := `If-None-Match must be "*" and cannot be combined with If-Match.`
			WriteError(w, invalidFields(service.FieldError{Field: "If-None-Match", Code: service.CodeInvalid, Message: msg}))
			return
		}
	} else {
		v, e := ifMatch(r)
		if e != nil {
			WriteError(w, e)
			return
		}
		ver = v
	}
	var req struct {
		RateToBase string `json:"rateToBase"`
	}
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	rate, created, err := a.Vendors.PutRate(r.Context(), CallerFrom(r.Context()).Actor, chi.URLParam(r, "currency"), req.RateToBase, ver)
	if err != nil {
		fail(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	setETag(w, rate.Version)
	WriteJSON(w, status, rate)
}

func (a *VendorsAPI) deleteRate(w http.ResponseWriter, r *http.Request) {
	ver, e := ifMatch(r)
	if e != nil {
		WriteError(w, e)
		return
	}
	if err := a.Vendors.DeleteRate(r.Context(), CallerFrom(r.Context()).Actor, chi.URLParam(r, "currency"), ver); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type partbookSupplierResp struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Website  string         `json:"website"`
	VendorID *bson.ObjectID `json:"vendorId"`
	// NameConflict is the local vendor using the company's name, for an unlinked company.
	NameConflict *struct {
		VendorID   bson.ObjectID `json:"vendorId"`
		VendorName string        `json:"vendorName"`
	} `json:"nameConflict"`
}

func (a *VendorsAPI) partbookSuppliers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, next, err := a.Vendors.ListPartbookSuppliers(r.Context(), CallerFrom(r.Context()).Actor, q.Get("q"), q.Get("cursor"))
	if err != nil {
		fail(w, r, err)
		return
	}
	resp := struct {
		Items      []partbookSupplierResp `json:"items"`
		NextCursor *string                `json:"nextCursor"`
	}{Items: make([]partbookSupplierResp, len(items))}
	for i, s := range items {
		resp.Items[i] = partbookSupplierResp{ID: s.ID, Name: s.Name, Website: s.Website, VendorID: s.VendorID}
		if s.NameConflict != nil {
			resp.Items[i].NameConflict = &struct {
				VendorID   bson.ObjectID `json:"vendorId"`
				VendorName string        `json:"vendorName"`
			}{s.NameConflict.VendorID, s.NameConflict.VendorName}
		}
	}
	if next != "" {
		resp.NextCursor = &next
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (a *VendorsAPI) partbookNameConflicts(w http.ResponseWriter, r *http.Request) {
	items, err := a.Vendors.ListPartbookNameConflicts(r.Context(), CallerFrom(r.Context()).Actor)
	if err != nil {
		fail(w, r, err)
		return
	}
	type item struct {
		ID         string        `json:"id"`
		Name       string        `json:"name"`
		Website    string        `json:"website"`
		VendorID   bson.ObjectID `json:"vendorId"`
		VendorName string        `json:"vendorName"`
	}
	resp := struct {
		Items []item `json:"items"`
	}{Items: make([]item, len(items))}
	for i, s := range items {
		resp.Items[i] = item{s.ID, s.Name, s.Website, s.NameConflict.VendorID, s.NameConflict.VendorName}
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (a *VendorsAPI) importFromPartbook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PartbookCompanyID string `json:"partbookCompanyId"`
	}
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	v, err := a.Vendors.ImportFromPartbook(r.Context(), CallerFrom(r.Context()).Actor, req.PartbookCompanyID)
	respondVendor(w, r, http.StatusCreated, v, err)
}

func (a *VendorsAPI) syncPartbook(w http.ResponseWriter, r *http.Request) {
	if err := a.Vendors.ScheduleSyncPartbook(r.Context(), CallerFrom(r.Context()).Actor); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
