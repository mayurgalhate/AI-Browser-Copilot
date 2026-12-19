import { describe, it, expect, vi } from 'vitest';
import { createSessionManager, SESSION_STORAGE_KEY, type StorageLike } from '../src/background/session';

describe('session persistence', () => {
  it('generates and persists a UUID session ID when storage is empty', async () => {
    const store: Record<string, any> = {};
    const storage: StorageLike = {
      get: vi.fn(async (keys) => {
        const res: Record<string, any> = {};
        for (const k of keys) res[k] = store[k];
        return res;
      }),
      set: vi.fn(async (items) => {
        Object.assign(store, items);
      }),
    };

    const mgr = createSessionManager(storage);
    const id = await mgr.getOrCreateSessionID();

    expect(id).toMatch(/^session_[0-9a-f-]{36}$/i);
    expect(store[SESSION_STORAGE_KEY]).toBe(id);
    expect(storage.set).toHaveBeenCalledTimes(1);
  });

  it('reuses existing session ID across simulated MV3 service worker restarts', async () => {
    const store: Record<string, any> = { [SESSION_STORAGE_KEY]: 'session_existing-1234' };
    const storage: StorageLike = {
      get: vi.fn(async () => ({ ...store })),
      set: vi.fn(async (items) => {
        Object.assign(store, items);
      }),
    };

    const mgr = createSessionManager(storage);
    const id = await mgr.getOrCreateSessionID();

    expect(id).toBe('session_existing-1234');
    expect(storage.set).not.toHaveBeenCalled();
  });

  it('handles concurrent initialization safely without generating duplicate IDs', async () => {
    const store: Record<string, any> = {};
    const storage: StorageLike = {
      get: vi.fn(async () => {
        await new Promise((r) => setTimeout(r, 15));
        return { ...store };
      }),
      set: vi.fn(async (items) => {
        Object.assign(store, items);
      }),
    };

    const mgr = createSessionManager(storage);
    const [id1, id2, id3] = await Promise.all([
      mgr.getOrCreateSessionID(),
      mgr.getOrCreateSessionID(),
      mgr.getOrCreateSessionID(),
    ]);

    expect(id1).toBe(id2);
    expect(id2).toBe(id3);
    expect(storage.get).toHaveBeenCalledTimes(1);
    expect(storage.set).toHaveBeenCalledTimes(1);
  });
});
