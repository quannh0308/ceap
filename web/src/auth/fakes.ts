import type { PkceDeps } from './pkce';

export interface FakePkceDeps extends PkceDeps {
  navigated: string[];
  stored: Map<string, string>;
  kept: Map<string, string>;
}

function fakeStorage(map: Map<string, string>): PkceDeps['storage'] {
  return {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => void map.set(k, v),
    removeItem: (k) => void map.delete(k),
  };
}

export function fakePkceDeps(fetchFn: typeof fetch = () => Promise.reject(new Error('no fetch'))): FakePkceDeps {
  const stored = new Map<string, string>();
  const kept = new Map<string, string>();
  const navigated: string[] = [];
  return {
    stored,
    kept,
    navigated,
    storage: fakeStorage(stored),
    persistent: fakeStorage(kept),
    randomBytes: (n) => new Uint8Array(n).fill(7),
    sha256: async (data) => new Uint8Array(32).fill(data.length).buffer,
    navigate: (url) => void navigated.push(url),
    fetchFn,
  };
}

export function makeJwt(expSeconds: number): string {
  return `h.${btoa(JSON.stringify({ exp: expSeconds }))}.s`;
}
