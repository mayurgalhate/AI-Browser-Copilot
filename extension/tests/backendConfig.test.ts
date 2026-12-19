import { describe, it, expect } from 'vitest';
import {
  API_BASE_KEY,
  API_TOKEN_KEY,
  DEFAULT_API_BASE,
  deriveWsUrl,
  loadBackendConfig,
  normalizeBackendUrl,
  saveBackendConfig,
} from '../src/config/backendConfig';

describe('backendConfig', () => {
  it('normalizes http/https URLs and strips trailing slashes', () => {
    expect(normalizeBackendUrl('https://copilot.example.com/')).toBe('https://copilot.example.com');
    expect(normalizeBackendUrl('  http://localhost:9090/// ')).toBe('http://localhost:9090');
    expect(() => normalizeBackendUrl('ftp://example.com')).toThrow();
    expect(() => normalizeBackendUrl('not-a-url')).toThrow();
  });

  it('derives ws:// and wss:// URLs accurately', () => {
    expect(deriveWsUrl('http://localhost:8080')).toBe('ws://localhost:8080');
    expect(deriveWsUrl('https://api.example.com/')).toBe('wss://api.example.com');
  });

  it('loads default config when storage is empty or invalid', async () => {
    const emptyCfg = await loadBackendConfig(async () => ({}));
    expect(emptyCfg.apiBase).toBe(DEFAULT_API_BASE);
    expect(emptyCfg.wsBase).toBe(deriveWsUrl(DEFAULT_API_BASE));
    expect(emptyCfg.apiToken).toBe('');

    const invalidCfg = await loadBackendConfig(async () => ({
      [API_BASE_KEY]: 'invalid-url',
      [API_TOKEN_KEY]: '  tok_123  ',
    }));
    expect(invalidCfg.apiBase).toBe(DEFAULT_API_BASE);
    expect(invalidCfg.apiToken).toBe('tok_123');
  });

  it('persists normalized config via saveBackendConfig', async () => {
    const store: Record<string, unknown> = {};
    const saved = await saveBackendConfig(
      async (items) => Object.assign(store, items),
      'https://copilot.example.com/',
      ' my-secret-token '
    );
    expect(saved).toEqual({
      apiBase: 'https://copilot.example.com',
      wsBase: 'wss://copilot.example.com',
      apiToken: 'my-secret-token',
    });
    expect(store[API_BASE_KEY]).toBe('https://copilot.example.com');
    expect(store[API_TOKEN_KEY]).toBe('my-secret-token');
  });
});
