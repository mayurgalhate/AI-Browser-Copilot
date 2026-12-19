/**
 * Bounded ID deduplicator to guarantee at-most-once execution for approvals and browser actions.
 */
export class BoundedIdSet {
  private readonly seen = new Set<string>();
  private readonly maxSize: number;

  constructor(maxSize = 500) {
    this.maxSize = maxSize;
  }

  /**
   * Records id if not yet seen; returns true on first sight, false if duplicate.
   */
  claim(id: string): boolean {
    if (!id) return true;
    if (this.seen.has(id)) return false;

    if (this.seen.size >= this.maxSize) {
      const oldest = this.seen.values().next().value;
      if (oldest !== undefined) {
        this.seen.delete(oldest);
      }
    }
    this.seen.add(id);
    return true;
  }
}
