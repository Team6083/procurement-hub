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

Only purchasers and system admins can use these endpoints. The company must exist and be a supplier. A name that clashes with another vendor's name or alias returns `422 vendor_name_taken`.

| Error | Meaning |
|---|---|
| `503 partbook_disabled` | `PARTBOOK_URL` is not set |
| `422 partbook_company_not_found` | partbook has no such company |
| `422 partbook_not_supplier` | the company is not marked as a supplier |
| `422 partbook_company_linked` | another vendor is already linked to it |
| `422 partbook_invalid_company` | partbook's name or website cannot be used for a vendor |
| `503 upstream_unavailable`, `504 upstream_timeout` | partbook failed or did not answer in `PARTBOOK_TIMEOUT` |

### In the web app

The web app has no import dialog: the sync creates a vendor for every new supplier company, and the only manual step is linking a company the sync skipped for a name clash (see [Skipped companies](#skipped-companies)). `GET /partbook/suppliers` and `POST /vendors/import-from-partbook` remain API-only.

The vendors list shows a *Linked to partbook* badge next to the status of every linked vendor. The vendor edit dialog shows *Linked to partbook* or *Not linked to partbook* at the top. A linked vendor's name, aliases, default currency and website are read-only there. **Unlink from partbook** asks for confirmation and then sends `PUT /api/v1/vendors/{id}` with the vendor's fields and no link: the vendor keeps its current name, aliases, default currency and website and becomes a normal local vendor. The next sync does not create a duplicate while that name (or an alias) is in use; if the vendor is renamed later, the sync creates a new vendor for the company.

## Sync

The background job `vendors.sync_partbook` runs at startup and then every `PARTBOOK_SYNC_INTERVAL` (default 6 hours, `0` turns the periodic run off). It mirrors partbook's supplier companies. It first lists all of them; if partbook fails at any point the run is aborted (and retried by the job runner with backoff), so a partial list is never read as "missing". Then:

- **A supplier company without a vendor** gets a new active vendor (name, aliases, website and default currency from partbook, the base currency when partbook has none; the same as the import).
- **A new company whose name or one of whose aliases equals any vendor's name or alias is skipped**: no vendor is created and nothing is linked automatically. It is logged and listed for purchasers (see below). Local vendors stay as they are; link one by hand with `PUT /api/v1/vendors/{id}` and `partbookCompanyId`. `GET /api/v1/partbook/suppliers` shows such a clash in `nameConflict`.
- **A linked vendor whose company is listed** gets the company's name, aliases, default currency and website. A name or alias that clashes with another vendor is skipped and logged. When the vendor is inactive because an earlier sync deactivated it, it is reactivated. A vendor a purchaser deactivated is never reactivated; changing `active` by hand clears the sync's mark.
- **A linked vendor whose company is not listed** is checked with partbook: if the company was deleted or is no longer a supplier, the vendor is set to `active = false` and marked as deactivated by the sync (the link stays). This happens on every run while the vendor is active: a vendor a purchaser reactivated is deactivated again by the next sync as long as its company is still not a supplier. Unlink it to keep it active. If partbook says it is still a supplier, the vendor is left alone.

**Sync with partbook** (`POST /api/v1/vendors/sync-partbook`) runs the job right away. When a sync is already running, it finishes first and one more run follows immediately, so a change made in partbook during the run is not missed; several requests during one run still cause only one more.

### Skipped companies

`GET /api/v1/partbook/name-conflicts` (purchasers and system admins; errors as for `/partbook/suppliers`) lists the supplier companies the sync skipped: those that are not linked and whose name or one of whose aliases equals a local vendor's name or alias, using the same check as the sync. It reads all of partbook's suppliers, is not paged (`{items}`) and is sorted by name. Each item has the company's `id`, `name` and `website` and the clashing vendor's `vendorId` and `vendorName`.

The vendors page shows a one-line warning above the list when there are any (purchasers and system admins, integration on; hidden when there are none), saying how many companies were not imported. Its **Review** button opens a dialog with one row per company: its name and website, the vendor that uses the name or alias, and a **Link to** button that links the company to that vendor with `PUT /api/v1/vendors/{id}` (the vendor's current fields plus `partbookCompanyId`). A linked company drops out of the list, and the dialog closes after the last one. An error from the server (for example `partbook_company_linked`) is shown in the row. A failure of the conflicts query shows an error above the list; the vendor list is not affected.

Each change is an audit event by the actor `system:partbook`: `vendor.partbook_created`, `vendor.partbook_synced`, `vendor.partbook_deactivated`, `vendor.partbook_reactivated`.

To run the sync now, use the **Sync with partbook** button on the vendors page (shown to purchasers and system admins when the integration is on) or `POST /api/v1/vendors/sync-partbook`, which schedules the job to run immediately and answers `202`. The page confirms with a toast, or shows a toast with the error when the job cannot be scheduled. The job runs in the background, so the list can take a moment to show the changes.
