import { describe, it, expect } from 'vitest';
import { BoundedIdSet } from '../src/background/actionDedup';

describe('BoundedIdSet (approval & browser action deduplication)', () => {
  it('allows first claim and rejects duplicate request IDs', () => {
    const dedup = new BoundedIdSet(10);
    expect(dedup.claim('req_nav_1')).toBe(true);
    expect(dedup.claim('req_nav_1')).toBe(false);
    expect(dedup.claim('req_nav_2')).toBe(true);
  });

  it('evicts oldest entries when reaching maxSize', () => {
    const dedup = new BoundedIdSet(2);
    expect(dedup.claim('a')).toBe(true);
    expect(dedup.claim('b')).toBe(true);
    expect(dedup.claim('c')).toBe(true); // evicts 'a'
    expect(dedup.claim('b')).toBe(false);
    expect(dedup.claim('a')).toBe(true); // 'a' was evicted
  });
});
