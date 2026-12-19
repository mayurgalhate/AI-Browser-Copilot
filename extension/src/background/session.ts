export const SESSION_STORAGE_KEY = 'copilot_session_id';

export interface StorageLike {
  get(keys: string[]): Promise<Record<string, any>>;
  set(items: Record<string, any>): Promise<void>;
}

export function createSessionManager(storage: StorageLike) {
  let cachedSessionID: string | null = null;
  let initPromise: Promise<string> | null = null;

  return {
    async getOrCreateSessionID(): Promise<string> {
      if (cachedSessionID) {
        return cachedSessionID;
      }
      if (initPromise) {
        return initPromise;
      }

      initPromise = (async () => {
        const stored = await storage.get([SESSION_STORAGE_KEY]);
        const existing = stored?.[SESSION_STORAGE_KEY];
        if (typeof existing === 'string' && existing.length > 0) {
          cachedSessionID = existing;
          return existing;
        }

        const generated = `session_${crypto.randomUUID()}`;
        await storage.set({ [SESSION_STORAGE_KEY]: generated });
        cachedSessionID = generated;
        return generated;
      })().finally(() => {
        initPromise = null;
      });

      return initPromise;
    },
  };
}
