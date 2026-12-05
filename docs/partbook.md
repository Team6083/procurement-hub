# partbook integration

procurement-hub can link its vendors to supplier companies in a partbook service. partbook owns who a company is (name and website); procurement-hub keeps the vendors and their purchasing fields (aliases, default currency, `active`, notes). Vendors are copied and synced, never read live, so purchasing keeps working when partbook is down.

The integration is off unless `PARTBOOK_URL` is set; `GET /api/v1/meta` then reports `partbookEnabled: true`. Setup: [`configuration.md`](configuration.md#partbook) (variables) and [`keycloak.md`](keycloak.md#partbook-integration) (the service account).

## Linking a vendor

A linked vendor stores the company id in `partbookCompanyId` (unique: one vendor per company). While it is linked, its name and website come from partbook and are read-only.

| Action | Endpoint |
|---|---|
| Find supplier companies | `GET /api/v1/partbook/suppliers?q=&cursor=`; each item has `vendorId`, the vendor already linked to it, or `null`, and `nameConflict` (`{vendorId, vendorName}` or `null`): set only for an unlinked company whose name equals a local vendor's name or alias |
| Create a vendor from a company | `POST /api/v1/vendors/import-from-partbook` with `{partbookCompanyId, defaultCurrency?}` |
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

### Import dialog

Purchasers and system admins can do the same in the web app: the **Import from partbook** button on the vendors page (shown next to **Add vendor** when the integration is on) opens a dialog that lists partbook's supplier companies. Typing in the search box filters them by name, and **Load more** shows the next page. Each row shows the company's name and website and depends on its state:

- **Linked**: a vendor is already linked to the company. The row shows a *Linked* badge and has no action.
- **Name clash**: the company is not linked, but a local vendor has the same name or alias. The row says that a vendor with that name already exists and offers **Link to** that vendor, which links it with `PUT /api/v1/vendors/{id}` (the vendor's current fields plus `partbookCompanyId`). Nothing is created.
- **Otherwise**: **Import** creates a vendor with `POST /api/v1/vendors/import-from-partbook`.

The vendors list shows a *Linked to partbook* badge next to the status of every linked vendor. The vendor edit dialog shows *Linked to partbook* or *Not linked to partbook* at the top. A linked vendor's name and website are read-only there. **Unlink from partbook** asks for confirmation and then sends `PUT /api/v1/vendors/{id}` with the vendor's fields and no link: the vendor keeps its current name and website and becomes a normal local vendor. The next sync does not create a duplicate while that name (or an alias) is in use; if the vendor is renamed later, the sync creates a new vendor for the company.

After a successful import or link the row changes to *Linked*. An error from the server (for example `partbook_company_linked` or `vendor_name_taken`) is shown in the row.

## Sync

The background job `vendors.sync_partbook` runs at startup and then every `PARTBOOK_SYNC_INTERVAL` (default 6 hours, `0` turns the periodic run off). It mirrors partbook's supplier companies. It first lists all of them; if partbook fails at any point the run is aborted (and retried by the job runner with backoff), so a partial list is never read as "missing". Then:

- **A supplier company without a vendor** gets a new active vendor (name and website from partbook, the base currency as default currency, the same defaults as the import).
- **A new company whose name equals any vendor's name or alias is skipped**: no vendor is created and nothing is linked automatically. It is logged and listed for purchasers (see below). Local vendors stay as they are; link one by hand with `PUT /api/v1/vendors/{id}` and `partbookCompanyId`. `GET /api/v1/partbook/suppliers` shows such a clash in `nameConflict`.
- **A linked vendor whose company is listed** gets the company's name and website. A name that clashes with another vendor is skipped and logged. When the vendor is inactive because an earlier sync deactivated it, it is reactivated. A vendor a purchaser deactivated is never reactivated; changing `active` by hand clears the sync's mark.
- **A linked vendor whose company is not listed** is checked with partbook: if the company was deleted or is no longer a supplier, the vendor is set to `active = false` and marked as deactivated by the sync (the link stays). If partbook says it is still a supplier, the vendor is left alone.

### Skipped companies

`GET /api/v1/partbook/name-conflicts` (purchasers and system admins; errors as for `/partbook/suppliers`) lists the supplier companies the sync skipped: those that are not linked and whose name equals a local vendor's name or alias, using the same check as the sync. It reads all of partbook's suppliers, is not paged (`{items}`) and is sorted by name. Each item has the company's `id`, `name` and `website` and the clashing vendor's `vendorId` and `vendorName`.

The vendors page shows them in a section above the list (purchasers and system admins, integration on; hidden when there are none) with a **Link to** button per company that links it to the clashing vendor. A failure of this query shows an error in the section only; the vendor list is not affected.

Each change is an audit event by the actor `system:partbook`: `vendor.partbook_created`, `vendor.partbook_synced`, `vendor.partbook_deactivated`, `vendor.partbook_reactivated`.

To run the sync now, use the **Sync with partbook** button on the vendors page (shown to purchasers and system admins when the integration is on) or `POST /api/v1/vendors/sync-partbook`, which schedules the job to run immediately and answers `202`. The job runs in the background, so the list can take a moment to show the changes.
