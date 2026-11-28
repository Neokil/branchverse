import { describe, expect, it } from 'vitest';

import { describeAge } from './RelativeTime';

describe('describeAge', () => {
  const now = new Date('2026-11-28T12:00:00Z');

  it.each([
    ['2026-11-28T11:59:30Z', 'just now'],
    ['2026-11-28T11:55:00Z', '5 minutes ago'],
    ['2026-11-28T09:00:00Z', '3 hours ago'],
    ['2026-11-26T11:00:00Z', '2 days ago'],
  ])('describes %s as %s', (value, expected) => {
    expect(describeAge(new Date(value), now)).toBe(expected);
  });
});
