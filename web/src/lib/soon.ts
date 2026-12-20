import { useEffect, useState } from 'react';

/** SOON_MS is how long side counts wait, so a page's own reads get the browser's few connections first. */
export const SOON_MS = import.meta.env.MODE === 'test' ? 0 : 2500;

/** useSoon turns true SOON_MS after the first render, or at once when the wait is 0. */
export function useSoon(ms = SOON_MS): boolean {
  const [ready, setReady] = useState(ms <= 0);
  useEffect(() => {
    if (ready) return undefined;
    const t = setTimeout(() => setReady(true), ms);
    return () => clearTimeout(t);
  }, [ready, ms]);
  return ready;
}
