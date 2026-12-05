import { expect, test } from '@playwright/test';
import { apiAs, openWithToken } from './support/api';
import { KEYCLOAK_URL, PARTBOOK_URL, REALM, runId } from './support/env';

// The backend reads partbook with the realm's service account (client credentials, audience partbook-api). A company
// created in partbook by a test fixture client shows up as a supplier and can be imported as a vendor.
test('a purchaser imports a partbook supplier as a vendor', async ({ browser, playwright }) => {
  const request = await playwright.request.newContext();
  const name = `Partbook Supplier ${runId()}`;

  const tokenRes = await request.post(`${KEYCLOAK_URL}/realms/${REALM}/protocol/openid-connect/token`, {
    form: { grant_type: 'client_credentials', client_id: 'partbook-e2e-seed', client_secret: 'e2e-only-seed-secret' },
  });
  expect(tokenRes.ok(), await tokenRes.text()).toBe(true);
  const seedToken = ((await tokenRes.json()) as { access_token: string }).access_token;
  const created = await request.post(`${PARTBOOK_URL}/api/v1/companies`, {
    data: { name, website: 'https://supplier.example.org', isSupplier: true },
    headers: { Authorization: `Bearer ${seedToken}` },
  });
  expect(created.ok(), await created.text()).toBe(true);
  const companyId = ((await created.json()) as { id: string }).id;

  const { context, token } = await openWithToken(browser, 'pat');
  const api = apiAs(request, token);
  const found = (await api('GET', `/partbook/suppliers?q=${encodeURIComponent(name)}`)).body.items as { id: string; vendorId: string | null }[];
  expect(found.map((c) => c.id)).toEqual([companyId]);
  expect(found[0]?.vendorId).toBeNull();

  const vendor = (await api('POST', '/vendors/import-from-partbook', { partbookCompanyId: companyId })).body;
  expect(vendor).toMatchObject({ name, website: 'https://supplier.example.org', partbookCompanyId: companyId, active: true });

  const after = (await api('GET', `/partbook/suppliers?q=${encodeURIComponent(name)}`)).body.items as { vendorId: string | null }[];
  expect(after[0]?.vendorId).toBe(vendor.id);
  await context.close();
});

// A company whose name a local vendor already has is skipped by the sync and listed as a name clash; the vendors page
// shows a notice for it, and the review dialog links the company to that vendor.
test('a purchaser links a name-clash partbook supplier from the vendors page', async ({ browser, playwright }) => {
  const request = await playwright.request.newContext();
  const name = `Partbook Clash ${runId()}`;
  const { context, page, token } = await openWithToken(browser, 'pat');
  const api = apiAs(request, token);
  const vendor = (await api('POST', '/vendors', { name, aliases: [], defaultCurrency: 'USD' })).body as { id: string };

  const tokenRes = await request.post(`${KEYCLOAK_URL}/realms/${REALM}/protocol/openid-connect/token`, {
    form: { grant_type: 'client_credentials', client_id: 'partbook-e2e-seed', client_secret: 'e2e-only-seed-secret' },
  });
  expect(tokenRes.ok(), await tokenRes.text()).toBe(true);
  const seedToken = ((await tokenRes.json()) as { access_token: string }).access_token;
  const created = await request.post(`${PARTBOOK_URL}/api/v1/companies`, {
    data: { name, website: 'https://supplier.example.org', isSupplier: true },
    headers: { Authorization: `Bearer ${seedToken}` },
  });
  expect(created.ok(), await created.text()).toBe(true);
  const companyId = ((await created.json()) as { id: string }).id;

  await page.goto('/purchasing/vendors');
  await page.getByRole('button', { name: 'Review', exact: true }).click();
  await page.getByRole('button', { name: `Link to ${name}`, exact: true }).click();
  await expect(page.getByText('Vendor linked.', { exact: true })).toBeVisible();
  const vendors = (await api('GET', '/vendors')).body.items as { id: string; partbookCompanyId: string | null }[];
  expect(vendors.find((v) => v.id === vendor.id)?.partbookCompanyId).toBe(companyId);
  await context.close();
});
