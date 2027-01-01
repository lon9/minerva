/** The longest delay setTimeout takes; a longer one fires at once. */
const MAX_TIMER_MS = 2 ** 31 - 1;

/**
 * Values with an expiry, at most `max` of them. One timer drops the expired ones, so a value does
 * not stay in memory past its lifetime. The timer does not keep the process alive.
 */
export class ExpiringCache<V> {
  private readonly entries = new Map<string, { value: V; expires: number }>();
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private readonly max: number,
    private readonly now: () => number,
  ) {}

  get size(): number {
    return this.entries.size;
  }

  /** The value, unless it has expired. */
  get(key: string): V | undefined {
    const entry = this.entries.get(key);
    if (entry && this.now() < entry.expires) return entry.value;
    this.entries.delete(key);
    return undefined;
  }

  /** Stores a value, dropping the one stored longest ago when the cache is full. */
  set(key: string, value: V, expires: number): void {
    this.dropExpired();
    this.entries.delete(key);
    const oldest = this.entries.keys().next();
    if (this.entries.size >= this.max && !oldest.done) this.entries.delete(oldest.value);
    this.entries.set(key, { value, expires });
    this.arm();
  }

  private dropExpired(): void {
    const at = this.now();
    for (const [key, entry] of this.entries) if (at >= entry.expires) this.entries.delete(key);
  }

  private arm(): void {
    clearTimeout(this.timer);
    this.timer = undefined;
    if (this.entries.size === 0) return;
    let soonest = Number.POSITIVE_INFINITY;
    for (const entry of this.entries.values()) soonest = Math.min(soonest, entry.expires);
    const delay = Math.min(Math.max(soonest - this.now(), 0), MAX_TIMER_MS);
    const timer = setTimeout(() => {
      this.dropExpired();
      this.arm();
    }, delay);
    // Node returns an object that would keep the process alive; browsers return a number.
    (timer as { unref?: () => void }).unref?.();
    this.timer = timer;
  }
}
