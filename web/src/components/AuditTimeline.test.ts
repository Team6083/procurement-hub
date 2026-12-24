import { describe, expect, it } from 'vitest';
import type { AuditEvent } from '../api/types';
import { groupByOperation, sharedComment } from './AuditTimeline';

const ev = (id: string, action: string, operationId?: string, comment?: string) => ({ id, action, operationId, comment }) as unknown as AuditEvent;
const ids = (groups: AuditEvent[][]) => groups.map((g) => g.map((e) => e.id));

describe('groupByOperation', () => {
  it('groups the events of one operation by action and leaves the others alone', () => {
    const events = [ev('1', 'item.returned', 'op1'), ev('2', 'item.approved', 'op1'), ev('3', 'item.returned', 'op1'), ev('4', 'item.returned', 'op2'), ev('5', 'item.returned'), ev('6', 'item.returned')];
    expect(ids(groupByOperation(events))).toEqual([['1', '3'], ['2'], ['4'], ['5'], ['6']]);
  });
});

describe('sharedComment', () => {
  it('is set only when every event has the same comment', () => {
    expect(sharedComment([ev('1', 'a', 'o', 'x'), ev('2', 'a', 'o', 'x')])).toBe('x');
    expect(sharedComment([ev('1', 'a', 'o', 'x'), ev('2', 'a', 'o', 'y')])).toBeUndefined();
  });
});
