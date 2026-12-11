const RENEW_EARLY_MS = 5 * 60 * 1000;

export function readExpiry(jwt: string): number | null {
  try {
    const part = jwt.split('.')[1].replace(/-/g, '+').replace(/_/g, '/');
    const claims = JSON.parse(atob(part)) as { exp?: unknown };
    return typeof claims.exp === 'number' ? claims.exp * 1000 : null;
  } catch {
    return null;
  }
}

export function computeRenewDelay(jwt: string, now: number): number | null {
  const expiry = readExpiry(jwt);
  if (expiry === null) return null;
  return Math.max(0, expiry - RENEW_EARLY_MS - now);
}
