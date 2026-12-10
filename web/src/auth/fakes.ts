import type { PkceDeps } from './pkce';

export interface FakePkceDeps extends PkceDeps {
  navigated: string[];
  stored: Map<string, string>;
}

export function fakePkceDeps(fetchFn: typeof fetch = () => Promise.reject(new Error('no fetch'))): FakePkceDeps {
  const stored = new Map<string, string>();
  const navigated: string[] = [];
  return {
    stored,
    navigated,
    storage: {
      getItem: (k) => stored.get(k) ?? null,
      setItem: (k, v) => void stored.set(k, v),
      removeItem: (k) => void stored.delete(k),
    },
    randomBytes: (n) => new Uint8Array(n).fill(7),
    sha256: async (data) => new Uint8Array(32).fill(data.length).buffer,
    navigate: (url) => void navigated.push(url),
    fetchFn,
  };
}
