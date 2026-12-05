# partbook integration

procurement-hub can link its vendors to supplier companies in a partbook service. partbook owns who a company is (name and website); procurement-hub keeps the vendors and their purchasing fields (aliases, default currency, `active`, notes). Vendors are copied and synced, never read live, so purchasing keeps working when partbook is down.

The integration is off unless `PARTBOOK_URL` is set; `GET /api/v1/meta` then reports `partbookEnabled: true`. Setup: [`configuration.md`](configuration.md#partbook) (variables) and [`keycloak.md`](keycloak.md#partbook-integration) (the service account).

## Linking a vendor

A linked vendor stores the company id in `partbookCompanyId` (unique: one vendor per company). While it is linked, its name and website come from partbook and are read-only.

| Action | Endpoint |
|---|---|
| Find supplier companies | `GET /api/v1/partbook/suppliers?q=&cursor=`; each item has `vendorId`, the vendor already linked to it, or `null` |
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

## Sync

The background job `vendors.sync_partbook` runs at startup and then every `PARTBOOK_SYNC_INTERVAL` (default 6 hours, `0` turns the periodic run off). For every linked vendor it:

- updates the name and website from partbook;
- sets `active = false` when the company was deleted or is no longer a supplier. The link stays, and a vendor is never reactivated automatically; a purchaser does that.

Each change is an audit event by the actor `system:partbook` (`vendor.partbook_synced`, `vendor.partbook_deactivated`). A new name that clashes with another vendor's name or alias is skipped and written to the server log only. If partbook is unreachable the run fails and the job runner retries it with backoff.

To run the sync now, use the **Sync with partbook** button on the vendors page (shown to purchasers and system admins when the integration is on) or `POST /api/v1/vendors/sync-partbook`, which schedules the job to run immediately and answers `202`. The job runs in the background, so the list can take a moment to show the changes.
