export const API_BASE_KEY = 'copilot_api_base';
export const API_TOKEN_KEY = 'copilot_api_token';

const envApiBase =
  typeof import.meta !== 'undefined' && (import.meta as any).env?.VITE_API_BASE
    ? String((import.meta as any).env.VITE_API_BASE)
    : 'http://localhost:8080';

export const DEFAULT_API_BASE = normalizeBackendUrl(envApiBase);

export interface StorageGet {
  (keys: string[]): Promise<Record<string, unknown>>;
}

export interface StorageSet {
  (items: Record<string, unknown>): Promise<void>;
}

export interface BackendConfig {
  apiBase: string;
  wsBase: string;
  apiToken: string;
}

/**
 * Validates and normalizes an HTTP/HTTPS backend base URL without trailing slash.
 */
export function normalizeBackendUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    throw new Error('Backend URL cannot be empty');
  }
  const parsed = new URL(trimmed);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('Backend URL must use http:// or https://');
  }
  return parsed.toString().replace(/\/+$/, '');
}

/**
 * Derives ws:// or wss:// base URL from a normalized http:// or https:// URL.
 */
export function deriveWsUrl(apiBase: string): string {
  const normalized = normalizeBackendUrl(apiBase);
  if (normalized.startsWith('https://')) {
    return 'wss://' + normalized.slice('https://'.length);
  }
  return 'ws://' + normalized.slice('http://'.length);
}

/**
 * Loads backend URL and API token from storage, falling back to build-time/dev defaults.
 */
export async function loadBackendConfig(get: StorageGet): Promise<BackendConfig> {
  try {
    const res = await get([API_BASE_KEY, API_TOKEN_KEY]);
    const rawBase = typeof res?.[API_BASE_KEY] === 'string' ? res[API_BASE_KEY] : '';
    const apiToken = typeof res?.[API_TOKEN_KEY] === 'string' ? res[API_TOKEN_KEY].trim() : '';

    let apiBase = DEFAULT_API_BASE;
    if (rawBase.trim()) {
      try {
        apiBase = normalizeBackendUrl(rawBase);
      } catch {
        apiBase = DEFAULT_API_BASE;
      }
    }

    return {
      apiBase,
      wsBase: deriveWsUrl(apiBase),
      apiToken,
    };
  } catch {
    return {
      apiBase: DEFAULT_API_BASE,
      wsBase: deriveWsUrl(DEFAULT_API_BASE),
      apiToken: '',
    };
  }
}

/**
 * Validates and persists backend URL and optional API token.
 */
export async function saveBackendConfig(
  set: StorageSet,
  rawApiBase: string,
  rawApiToken: string
): Promise<BackendConfig> {
  const apiBase = normalizeBackendUrl(rawApiBase);
  const apiToken = rawApiToken.trim();
  await set({
    [API_BASE_KEY]: apiBase,
    [API_TOKEN_KEY]: apiToken,
  });
  return {
    apiBase,
    wsBase: deriveWsUrl(apiBase),
    apiToken,
  };
}
