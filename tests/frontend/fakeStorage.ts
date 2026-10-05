// Browser-boundary fakes for the Storage API (Node has no localStorage).
export type StorageOperation = "getItem" | "setItem" | "removeItem";

export class MemoryStorage implements Storage {
  [name: string]: any;
  readonly values = new Map<string, string>();

  get length(): number {
    return this.values.size;
  }
  clear(): void {
    this.values.clear();
  }
  getItem(key: string): string | null {
    return this.values.get(key) ?? null;
  }
  key(index: number): string | null {
    return [...this.values.keys()][index] ?? null;
  }
  removeItem(key: string): void {
    this.values.delete(key);
  }
  setItem(key: string, value: string): void {
    this.values.set(key, value);
  }
}

// Behaves like MemoryStorage except that the listed operations throw, like a
// browser with blocked site data or an exhausted quota.
export class FaultyStorage extends MemoryStorage {
  private readonly faults: ReadonlySet<StorageOperation>;

  constructor(faults: readonly StorageOperation[]) {
    super();
    this.faults = new Set(faults);
  }
  private guard(operation: StorageOperation): void {
    if (this.faults.has(operation)) {
      throw new Error(`${operation} blocked`);
    }
  }
  override getItem(key: string): string | null {
    this.guard("getItem");
    return super.getItem(key);
  }
  override setItem(key: string, value: string): void {
    this.guard("setItem");
    super.setItem(key, value);
  }
  override removeItem(key: string): void {
    this.guard("removeItem");
    super.removeItem(key);
  }
}
