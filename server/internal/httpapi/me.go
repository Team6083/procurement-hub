package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/service"
)

// MeAPI serves /me, /users and /admin/role-mappings.
type MeAPI struct {
	Users        *service.Users
	RoleMappings *service.RoleMappings
}

func (a *MeAPI) Mount(r chi.Router) {
	r.Get("/me", a.me)
	r.Patch("/me", a.patchMe)
	r.Get("/users", a.users)
	r.Get("/admin/role-mappings", a.listRules)
	r.Post("/admin/role-mappings", a.createRule)
	r.Put("/admin/role-mappings/{id}", a.putRule)
	r.Delete("/admin/role-mappings/{id}", a.deleteRule)
}

type membershipResp struct {
	TeamID              bson.ObjectID `json:"teamId"`
	Slug                string        `json:"slug"`
	Name                string        `json:"name"`
	Role                domain.Role   `json:"role"`
	SSORole             domain.Role   `json:"ssoRole"`
	ManualRole          domain.Role   `json:"manualRole"`
	SSOSubgroupID       *string       `json:"ssoSubgroupId"`
	DefaultSubgroupID   string        `json:"defaultSubgroupId"`
	EffectiveSubgroupID *string       `json:"effectiveSubgroupId"`
}

type meResp struct {
	*domain.User
	Memberships   []membershipResp `json:"memberships"`
	IsSystemAdmin bool             `json:"isSystemAdmin"`
	IsPurchaser   bool             `json:"isPurchaser"`
	IsReceiver    bool             `json:"isReceiver"`
}

func (a *MeAPI) respondMe(w http.ResponseWriter, r *http.Request, status int, u *domain.User) {
	c := CallerFrom(r.Context())
	ms, err := a.Users.Memberships(r.Context(), u.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]membershipResp, 0, len(ms))
	for _, m := range ms {
		out = append(out, membershipResp{
			TeamID: m.TeamID, Slug: m.Slug, Name: m.Name, Role: m.Role, SSORole: m.SSORole, ManualRole: m.ManualRole,
			SSOSubgroupID: nullable(m.SSOSubgroupID), DefaultSubgroupID: m.DefaultSubgroupID,
			EffectiveSubgroupID: nullable(m.EffectiveSubgroupID),
		})
	}
	setETag(w, u.Version)
	WriteJSON(w, status, meResp{User: u, Memberships: out, IsSystemAdmin: c.Actor.IsSystemAdmin,
		IsPurchaser: c.Actor.IsPurchaser, IsReceiver: c.Actor.IsReceiver})
}

func (a *MeAPI) me(w http.ResponseWriter, r *http.Request) {
	a.respondMe(w, r, http.StatusOK, CallerFrom(r.Context()).User)
}

func (a *MeAPI) patchMe(w http.ResponseWriter, r *http.Request) {
	ver, e := ifMatch(r)
	if e != nil {
		WriteError(w, e)
		return
	}
	var req struct {
		Locale            *domain.Locale                      `json:"locale"`
		NotificationPrefs *map[string]domain.NotificationPref `json:"notificationPrefs"`
	}
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	u, err := a.Users.UpdateProfile(r.Context(), CallerFrom(r.Context()).User.ID, ver,
		service.ProfilePatch{Locale: req.Locale, NotificationPrefs: req.NotificationPrefs})
	if err != nil {
		fail(w, r, err)
		return
	}
	a.respondMe(w, r, http.StatusOK, u)
}

type userResp struct {
	ID          bson.ObjectID       `json:"id"`
	Username    string              `json:"username"`
	DisplayName string              `json:"displayName"`
	Profile     *domain.NameProfile `json:"profile,omitempty"`
	Email       string              `json:"email"`
}

func (a *MeAPI) users(w http.ResponseWriter, r *http.Request) {
	us, err := a.Users.Search(r.Context(), CallerFrom(r.Context()).Actor, r.URL.Query().Get("q"), r.URL.Query().Get("role"))
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]userResp, 0, len(us))
	for _, u := range us {
		out = append(out, userResp{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Profile: u.Profile, Email: u.Email})
	}
	WriteJSON(w, http.StatusOK, wholeList(out))
}

func (a *MeAPI) listRules(w http.ResponseWriter, r *http.Request) {
	rs, err := a.RoleMappings.List(r.Context(), CallerFrom(r.Context()).Actor)
	if err != nil {
		fail(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, wholeList(rs))
}

type ruleReq struct {
	Claim       domain.Claim `json:"claim"`
	Pattern     string       `json:"pattern"`
	Team        string       `json:"team"`
	Role        domain.Role  `json:"role"`
	Enabled     bool         `json:"enabled"`
	Description string       `json:"description"`
	Subgroup    string       `json:"subgroup"`
}

func (a *MeAPI) createRule(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	m, err := a.RoleMappings.Create(r.Context(), CallerFrom(r.Context()).Actor, req.mapping())
	if err != nil {
		fail(w, r, err)
		return
	}
	setETag(w, m.Version)
	WriteJSON(w, http.StatusCreated, m)
}

func (r ruleReq) mapping() domain.RoleMapping {
	return domain.RoleMapping{Claim: r.Claim, Pattern: r.Pattern, Team: r.Team, Role: r.Role, Enabled: r.Enabled, Description: r.Description, Subgroup: r.Subgroup}
}

// putRule replaces all editable fields (omitted fields are cleared).
func (a *MeAPI) putRule(w http.ResponseWriter, r *http.Request) {
	ver, e := ifMatch(r)
	if e != nil {
		WriteError(w, e)
		return
	}
	var req ruleReq
	if e := decode(r, &req); e != nil {
		WriteError(w, e)
		return
	}
	m, err := a.RoleMappings.Replace(r.Context(), CallerFrom(r.Context()).Actor, chi.URLParam(r, "id"), ver, req.mapping())
	if err != nil {
		fail(w, r, err)
		return
	}
	setETag(w, m.Version)
	WriteJSON(w, http.StatusOK, m)
}

func (a *MeAPI) deleteRule(w http.ResponseWriter, r *http.Request) {
	ver, e := ifMatch(r)
	if e != nil {
		WriteError(w, e)
		return
	}
	if err := a.RoleMappings.Delete(r.Context(), CallerFrom(r.Context()).Actor, chi.URLParam(r, "id"), ver); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// nullable is a pointer to v, or nil for "" (the JSON null of an unset id).
func nullable(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
