# partbook integration

procurement-hub can link its vendors to supplier companies in a partbook service. partbook owns who a company is (name, website, aliases and default currency); procurement-hub keeps the vendors and their purchasing fields (`active`, notes). Vendors are copied and synced, never read live, so purchasing keeps working when partbook is down.

The integration is off unless `PARTBOOK_URL` is set; `GET /api/v1/meta` then reports `partbookEnabled: true`. Setup: [`configuration.md`](configuration.md#partbook) (variables) and [`keycloak.md`](keycloak.md#partbook-integration) (the service account).

## Linking a vendor

A linked vendor stores the company id in `partbookCompanyId` (unique: one vendor per company). While it is linked, its name, aliases, default currency and website come from partbook and are read-only. A partbook company without a default currency, or with one the hub does not support, gives the vendor the base currency.

| Action | Endpoint |
|---|---|
| Find supplier companies | `GET /api/v1/partbook/suppliers?q=&cursor=`; each item has `vendorId`, the vendor already linked to it, or `null`, and `nameConflict` (`{vendorId, vendorName}` or `null`): set only for an unlinked company whose name or one of whose aliases equals a local vendor's name or alias |
| Create a vendor from a company | `POST /api/v1/vendors/import-from-partbook` with `{partbookCompanyId}` |
| Link or unlink an existing vendor | `PUT /api/v1/vendors/{id}` with or without `partbookCompanyId` (`PUT` replaces, so omitting it unlinks) |

An unlinked vendor keeps its current name, aliases, default currency and website and becomes a normal local vendor. The next sync does not create a duplicate while that name (or an alias) is in use; if the vendor is renamed later, the sync creates a new vendor for the company.

Only purchasers and system admins can use these endpoints. The company must exist and be a supplier. A name that clashes with another vendor's name or alias returns `422 vendor_name_taken`.

| Error | Meaning |
|---|---|
| `503 partbook_disabled` | `PARTBOOK_URL` is not set |
| `422 partbook_company_not_found` | partbook has no such company |
| `422 partbook_not_supplier` | the company is not marked as a supplier |
| `422 partbook_company_linked` | another vendor is already linked to it |
| `422 partbook_invalid_company` | partbook's name or website cannot be used for a vendor |
| `503 upstream_unavailable`, `504 upstream_timeout` | partbook failed or did not answer in `PARTBOOK_TIMEOUT` |

## Sync

The background job `vendors.sync_partbook` runs at startup and then every `PARTBOOK_SYNC_INTERVAL` (default 6 hours, `0` turns the periodic run off). It mirrors partbook's supplier companies. It first lists all of them; if partbook fails at any point the run is aborted (and retried by the job runner with backoff), so a partial list is never read as "missing". Then:

- **A supplier company without a vendor** gets a new active vendor (name, aliases, website and default currency from partbook, the base currency when partbook has none; the same as the import).
- **A new company whose name or one of whose aliases equals any vendor's name or alias is skipped**: no vendor is created and nothing is linked automatically. It is logged and listed for purchasers (see below). Local vendors stay as they are; link one by hand with `PUT /api/v1/vendors/{id}` and `partbookCompanyId`. `GET /api/v1/partbook/suppliers` shows such a clash in `nameConflict`.
- **A linked vendor whose company is listed** gets the company's name, aliases, default currency and website. A name or alias that clashes with another vendor is skipped and logged. When the vendor is inactive because an earlier sync deactivated it, it is reactivated. A vendor a purchaser deactivated is never reactivated; changing `active` by hand clears the sync's mark.
- **A linked vendor whose company is not listed** is checked with partbook: if the company was deleted or is no longer a supplier, the vendor is set to `active = false` and marked as deactivated by the sync (the link stays). This happens on every run while the vendor is active: a vendor a purchaser reactivated is deactivated again by the next sync as long as its company is still not a supplier. Unlink it to keep it active. If partbook says it is still a supplier, the vendor is left alone.

`POST /api/v1/vendors/sync-partbook` (purchasers and system admins) schedules the job to run right away and answers `202`; the job runs in the background, so the vendors can take a moment to change. When a sync is already running, it finishes first and one more run follows immediately, so a change made in partbook during the run is not missed; several requests during one run still cause only one more.

### Skipped companies

`GET /api/v1/partbook/name-conflicts` (purchasers and system admins; errors as for `/partbook/suppliers`) lists the supplier companies the sync skipped: those that are not linked and whose name or one of whose aliases equals a local vendor's name or alias, using the same check as the sync. It reads all of partbook's suppliers, is not paged (`{items}`) and is sorted by name. Each item has the company's `id`, `name` and `website` and the clashing vendor's `vendorId` and `vendorName`. To resolve one, link the company to that vendor with `PUT /api/v1/vendors/{id}` (the vendor's current fields plus `partbookCompanyId`); it then drops out of the list.

Each change is an audit event by the actor `system:partbook`: `vendor.partbook_created`, `vendor.partbook_synced`, `vendor.partbook_deactivated`, `vendor.partbook_reactivated`.
