package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

type MetaInfo struct {
	Build               Version
	BaseCurrency        string
	SupportedCurrencies []string
	LookupEnabled       bool
	EmailEnabled        bool
	PartbookEnabled     bool
}

// MountMeta registers the unauthenticated GET /api/v1/meta.
func MountMeta(r chi.Router, m MetaInfo) {
	r.Get("/api/v1/meta", func(w http.ResponseWriter, req *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{
			"build": map[string]any{
				"version": nullIf(m.Build.Version, ""),
				"commit":  commitOrNil(m.Build.Commit),
				"builtAt": nullIf(m.Build.BuiltAt, ""),
			},
			"baseCurrency":        m.BaseCurrency,
			"supportedCurrencies": m.SupportedCurrencies,
			"lookupEnabled":       m.LookupEnabled,
			"emailEnabled":        m.EmailEnabled,
			"partbookEnabled":     m.PartbookEnabled,
		})
	})
}

// commitOrNil is null for an unknown commit: "unknown" or empty.
func commitOrNil(c string) any {
	if c == "" {
		return nil
	}
	return nullIf(c, "unknown")
}

// nullIf returns nil (JSON null) when s equals empty, else s.
func nullIf(s, empty string) any {
	if s == empty {
		return nil
	}
	return s
}
