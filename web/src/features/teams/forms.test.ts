import { describe, expect, it } from 'vitest';
import type { Team } from '../../api/types';
import { diffGeneral, toForm } from './general';
import { cleanPriorityLabels, closestPriority, offeredPriorities, priorityLabel } from './priority';
import { createTeamSchema, roleMappingSchema } from './schemas';

const team = {
  id: '1', slug: 't', name: 'Lab', description: 'd', visibility: 'public', locale: 'en',
  priorityLabels: { '5': 'Urgent' }, enabledPriorities: [1, 2, 3, 4, 5], subgroups: [], archived: false,
  createdAt: '', updatedAt: '', version: 3,
} as Team;

describe('priority labels', () => {
  it('falls back to the default label when blank', () => {
    const def = (k: string) => `default ${k}`;
    expect(priorityLabel({ '5': 'Urgent' }, '5', def)).toBe('Urgent');
    expect(priorityLabel({ '5': '  ' }, '5', def)).toBe('default 5');
    expect(priorityLabel(null, '3', def)).toBe('default 3');
  });
  it('drops blank labels from the request', () => {
    expect(cleanPriorityLabels({ '1': ' a ', '2': '', '5': '  ' })).toEqual({ '1': 'a' });
  });
});

describe('offered priorities', () => {
  it('lists the most urgent first and keeps the item\'s own', () => {
    expect(offeredPriorities([1, 3, 5])).toEqual(['5', '3', '1']);
    expect(offeredPriorities([1, 3], '4')).toEqual(['4', '3', '1']);
    expect(offeredPriorities(undefined)).toHaveLength(5);
  });
  it('defaults to P3 or the closest one, the less urgent on a tie', () => {
    expect(closestPriority([1, 2, 3, 4, 5])).toBe('3');
    expect(closestPriority([2, 4])).toBe('2');
    expect(closestPriority([1, 4])).toBe('4');
    expect(closestPriority([1, 3], '5')).toBe('3');
  });
});

describe('diffGeneral', () => {
  it('sends only changed fields', () => {
    expect(diffGeneral(team, toForm(team))).toEqual({});
    const f = toForm(team);
    f.name = ' New ';
    f.priority['2'] = 'Two';
    expect(diffGeneral(team, f)).toEqual({ name: 'New', priorityLabels: { '5': 'Urgent', '2': 'Two' } });
    expect(diffGeneral(team, { ...toForm(team), enabledPriorities: [1, 5] })).toEqual({ enabledPriorities: [1, 5] });
  });
});

describe('schemas', () => {
  it('validates slugs like the server', () => {
    const ok = { name: 'n', description: '', firstAdminUserId: 'u' };
    expect(createTeamSchema.safeParse({ ...ok, slug: 'my-team-2' }).success).toBe(true);
    for (const slug of ['', 'My', '-a', 'a-', 'a--b', 'a_b']) expect(createTeamSchema.safeParse({ ...ok, slug }).success).toBe(false);
  });
  it('requires pattern and team for role mappings', () => {
    const base = { claim: 'groups', pattern: '/teams/*/members', team: '$1', role: 'member', enabled: true, description: '', subgroup: '' };
    expect(roleMappingSchema.safeParse(base).success).toBe(true);
    expect(roleMappingSchema.safeParse({ ...base, subgroup: '$2' }).success).toBe(true);
    expect(roleMappingSchema.safeParse({ ...base, subgroup: ' $2' }).success).toBe(false); // the server rejects outer spaces
    expect(roleMappingSchema.safeParse({ ...base, pattern: ' ' }).success).toBe(false);
  });
});
