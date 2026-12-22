export interface Claims {
  email?: string;
  username?: string;
  sub?: string;
  groups: string[];
}

export function readClaims(jwt: string | null): Claims {
  try {
    const part = (jwt ?? '').split('.')[1].replace(/-/g, '+').replace(/_/g, '/');
    const raw = JSON.parse(atob(part)) as Record<string, unknown>;
    const groups = Array.isArray(raw['cognito:groups']) ? (raw['cognito:groups'] as string[]) : [];
    return { email: raw.email as string | undefined, username: raw['cognito:username'] as string | undefined, sub: raw.sub as string | undefined, groups };
  } catch {
    return { groups: [] };
  }
}

export function canApproveRuns(claims: Claims, approvers: string[], demo = false): boolean {
  if (demo || approvers.length === 0) return true;
  return approvers.some((a) => a === claims.email || a === claims.username);
}

export function isAppApprover(claims: Claims, demo = false): boolean {
  return demo || claims.groups.includes('approvers');
}
