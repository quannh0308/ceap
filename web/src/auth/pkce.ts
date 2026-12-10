import type { AppConfig } from '../config';

export type AuthConfig = Pick<AppConfig, 'clientId' | 'hostedUiDomain' | 'redirectUri'>;

export interface Tokens {
  idToken: string;
  accessToken: string;
  refreshToken?: string;
}

export interface PkceDeps {
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;
  randomBytes: (n: number) => Uint8Array;
  sha256: (data: Uint8Array<ArrayBuffer>) => Promise<ArrayBuffer>;
  navigate: (url: string) => void;
  fetchFn: typeof fetch;
}

const VERIFIER_KEY = 'ceap.pkce.verifier';
const STATE_KEY = 'ceap.pkce.state';

export function encodeBase64Url(bytes: Uint8Array): string {
  let text = '';
  for (const b of bytes) text += String.fromCharCode(b);
  return btoa(text).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export function browserPkceDeps(): PkceDeps {
  return {
    storage: window.sessionStorage,
    randomBytes: (n) => crypto.getRandomValues(new Uint8Array(n)),
    sha256: (data) => crypto.subtle.digest('SHA-256', data),
    navigate: (url) => window.location.assign(url),
    fetchFn: (...args) => fetch(...args),
  };
}

export async function startPkceSignIn(cfg: AuthConfig, deps: PkceDeps): Promise<void> {
  const verifier = encodeBase64Url(deps.randomBytes(32));
  const state = encodeBase64Url(deps.randomBytes(16));
  const challenge = encodeBase64Url(new Uint8Array(await deps.sha256(new TextEncoder().encode(verifier))));
  deps.storage.setItem(VERIFIER_KEY, verifier);
  deps.storage.setItem(STATE_KEY, state);
  const query = new URLSearchParams({
    response_type: 'code',
    client_id: cfg.clientId,
    redirect_uri: cfg.redirectUri,
    scope: 'openid email',
    code_challenge_method: 'S256',
    code_challenge: challenge,
    state,
  });
  deps.navigate(`${cfg.hostedUiDomain}/oauth2/authorize?${query.toString()}`);
}

export async function finishPkceSignIn(cfg: AuthConfig, url: URL, deps: PkceDeps): Promise<Tokens> {
  const code = url.searchParams.get('code');
  const verifier = deps.storage.getItem(VERIFIER_KEY);
  const expectedState = deps.storage.getItem(STATE_KEY);
  deps.storage.removeItem(VERIFIER_KEY);
  deps.storage.removeItem(STATE_KEY);
  if (!code || !verifier) throw new Error('sign-in: missing code or verifier');
  if (url.searchParams.get('state') !== expectedState) throw new Error('sign-in: state does not match');
  const body = new URLSearchParams({
    grant_type: 'authorization_code',
    client_id: cfg.clientId,
    redirect_uri: cfg.redirectUri,
    code,
    code_verifier: verifier,
  });
  const response = await deps.fetchFn(`${cfg.hostedUiDomain}/oauth2/token`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body,
  });
  if (!response.ok) throw new Error(`sign-in: token exchange ${response.status}`);
  const json = (await response.json()) as { id_token: string; access_token: string; refresh_token?: string };
  return { idToken: json.id_token, accessToken: json.access_token, refreshToken: json.refresh_token };
}
