import { toaster } from '@team6083/ui';
import { useTranslation } from 'react-i18next';
import type { Vendor } from '../../api/types';
import { usePutVendor } from '../../api/vendors';

/** Links a partbook company to an existing vendor: PUT /vendors/{id} with the vendor's current fields plus the company id. */
export function useLinkCompany(companyId: string) {
  const { t } = useTranslation('admin');
  const put = usePutVendor();
  const link = (vendor: Vendor) =>
    put.mutate({
      vendor,
      body: {
        name: vendor.name, aliases: vendor.aliases, defaultCurrency: vendor.defaultCurrency, website: vendor.website,
        notes: vendor.notes, active: vendor.active, partbookCompanyId: companyId,
      },
    }, { onSuccess: () => toaster.success({ title: t('vendors.linkedToast') }) });
  return { link, isPending: put.isPending, error: put.error };
}
