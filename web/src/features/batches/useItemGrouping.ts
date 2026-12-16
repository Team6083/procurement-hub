import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Item, Team } from '../../api/types';
import { PRIORITIES, priorityLabel } from '../teams/priority';
import { GROUP_BYS, loadGroupBy, orderByGroup, saveGroupBy, type GroupBy } from './grouping';

interface Options {
  team: Team | undefined;
  nameOf: (id: string) => string;
  purchasing: boolean;
  /** Whether the caller may see who requested an item; only then can items be grouped by requester. */
  internal: boolean;
}

/** How a batch's items are grouped, their group names, and the items ordered by group. */
export function useItemGrouping(visible: Item[], { team, nameOf, purchasing, internal }: Options) {
  const { t } = useTranslation('batches');
  const options = GROUP_BYS.filter((g) => g !== 'requester' || internal).map((g) => ({ value: g, label: t(`grouping.${g}`) }));

  // Grouping is a display choice, not a filter: it stays when the filters are cleared and is remembered across visits.
  const [choice, setChoice] = useState<GroupBy | null>(loadGroupBy);
  const groupBy: GroupBy | null = choice === 'requester' && !internal ? null : choice;
  /** Groups by `v`, or not at all when it is null or not a way to group. */
  const chooseGroup = (v: string | null) => { const by = GROUP_BYS.find((g) => g === v) ?? null; setChoice(by); saveGroupBy(by); };

  const groupName = (key: string): string => {
    if (!key) return '—';
    switch (groupBy) {
      case 'subgroup': return team?.subgroups.find((g) => g.id === key)?.name ?? '—';
      case 'requester': return nameOf(key);
      case 'priority': return `P${key} - ${priorityLabel(team?.priorityLabels, key as (typeof PRIORITIES)[number], (k) => t(`teams:priority.default.${k}`))}`;
      case 'status': return t(`${purchasing ? 'fulfillment' : 'itemStatus'}.${key}`, { defaultValue: key });
      default: return key;
    }
  };
  const grouped = useMemo(() => orderByGroup(visible, groupBy, purchasing, groupName), [visible, groupBy, purchasing, team, nameOf]); // eslint-disable-line react-hooks/exhaustive-deps

  return { groupBy, chooseGroup, groupName, grouped, options };
}
