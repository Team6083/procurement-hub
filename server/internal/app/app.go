// Package app assembles the HTTP application (middleware chain and routes) so
// that production code and HTTP-level tests share exactly the same router.
package app

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/team6083/procurement-hub/server/internal/audit"
	"github.com/team6083/procurement-hub/server/internal/config"
	"github.com/team6083/procurement-hub/server/internal/domain"
	"github.com/team6083/procurement-hub/server/internal/httpapi"
	"github.com/team6083/procurement-hub/server/internal/lookup"
	"github.com/team6083/procurement-hub/server/internal/ops"
	"github.com/team6083/procurement-hub/server/internal/partbook"
	"github.com/team6083/procurement-hub/server/internal/service"
	"github.com/team6083/procurement-hub/server/internal/store"
)

// Deps are the collaborators the HTTP application needs.
type Deps struct {
	Config        *config.Config
	Store         *store.Store
	Verifier      httpapi.TokenVerifier
	RoleMappings  *service.RoleMappings
	Version       httpapi.Version
	Metrics       *ops.HTTPMetrics // optional
	LookupMetrics *lookup.Metrics  // optional
	Logger        *slog.Logger     // access log; nil means slog.Default()
	// Partbook replaces the client built from the configuration (tests); it is
	// only used when PARTBOOK_URL is set.
	Partbook partbook.Client
}

// App holds the services background jobs share with the HTTP handlers.
type App struct {
	Batches *service.Batches
	Orders  *service.VendorOrders
	Vendors *service.Vendors
	// Partbook is nil when PARTBOOK_URL is unset (integration disabled).
	Partbook partbook.Client
}

// NewHandler builds the API router. It also returns the services so
// background jobs can share them.
func NewHandler(d Deps) (http.Handler, *App) {
	cfg, st := d.Config, d.Store
	r := chi.NewRouter()
	// Order matters: common headers first so every response (errors and
	// CORS preflights included) carries them; Instrument wraps everything
	// below so the access log sees the final status.
	r.Use(ops.NoSniff)
	r.Use(ops.RequestID)
	r.Use(httpapi.VersionHeaders(d.Version))
	r.Use(ops.Instrument(ops.InstrumentOptions{Metrics: d.Metrics, Logger: d.Logger}))
	r.Use(httpapi.Recover(d.Logger))
	r.Use(httpapi.CORS(cfg.CORSAllowedOrigins))
	r.Use(httpapi.MaxBody(1 << 20))

	httpapi.MountMeta(r, httpapi.MetaInfo{
		Build:               d.Version,
		BaseCurrency:        cfg.BaseCurrency,
		SupportedCurrencies: cfg.SupportedCurrencies,
		LookupEnabled:       cfg.LookupProvider != "none",
		EmailEnabled:        cfg.EmailEnabled,
		PartbookEnabled:     cfg.PartbookURL != "",
	})

	log := audit.New(st.DB)
	identity := service.NewIdentity(st, log, cfg.MembershipSyncClients)
	teams := service.NewTeams(st, log, cfg.BaseCurrency, cfg.SupportedCurrencies)
	users := service.NewUsers(st)
	batches := service.NewBatches(st, log, cfg.SupportedCurrencies,
		domain.Currencies{Base: cfg.BaseCurrency, BaseDecimals: cfg.BaseCurrencyDecimals})
	items := service.NewItems(st, log, batches)
	orders := service.NewVendorOrders(st, log, batches, cfg.SupportedCurrencies)
	deliveries := service.NewDeliveries(st, log, batches, orders)

	var provider lookup.ProductLookupProvider // nil: LOOKUP_PROVIDER=none
	if cfg.LookupProvider == "partfinder" {
		provider = &lookup.Partfinder{BaseURL: cfg.PartfinderURL, DefaultCurrency: cfg.PartfinderPriceCurrency, Timeout: cfg.LookupTimeout}
	}
	provider = lookup.Instrument(provider, d.LookupMetrics)
	lookups := service.NewLookups(provider, st, domain.Currencies{Base: cfg.BaseCurrency, BaseDecimals: cfg.BaseCurrencyDecimals})

	var pb partbook.Client // nil: PARTBOOK_URL unset
	if cfg.PartbookURL != "" && d.Partbook != nil {
		pb = d.Partbook
	} else if cfg.PartbookURL != "" {
		pb = &partbook.HTTPClient{
			BaseURL: cfg.PartbookURL, Timeout: cfg.PartbookTimeout,
			Tokens: &partbook.TokenSource{
				TokenURL: cfg.PartbookTokenURL, Issuer: cfg.OIDCIssuer,
				ClientID: cfg.PartbookClientID, ClientSecret: cfg.PartbookClientSecret, Timeout: cfg.PartbookTimeout,
			},
		}
	}

	vendors := service.NewVendors(st, log, cfg.BaseCurrency, cfg.SupportedCurrencies, pb)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(httpapi.Authenticate(d.Verifier, d.Config.AllowedRoles, identity, teams))
		(&httpapi.TeamsAPI{Teams: teams}).Mount(r)
		(&httpapi.VendorsAPI{Vendors: vendors}).Mount(r)
		(&httpapi.LookupAPI{Lookups: lookups}).Mount(r)
		(&httpapi.MeAPI{Users: users, RoleMappings: d.RoleMappings}).Mount(r)
		(&httpapi.BatchesAPI{
			Batches: batches, Items: items, Tasks: service.NewTasks(st),
			Timeline: service.NewTimeline(st, log, batches, items, orders),
		}).Mount(r)
		(&httpapi.VendorOrdersAPI{Orders: orders}).Mount(r)
		(&httpapi.DeliveriesAPI{Deliveries: deliveries}).Mount(r)
	})
	return r, &App{Batches: batches, Orders: orders, Vendors: vendors, Partbook: pb}
}
