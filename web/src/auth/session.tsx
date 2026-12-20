import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { AppConfig } from '../config';
import { computeRenewDelay } from './jwt';
import { browserPkceDeps, buildLogoutUrl, finishPkceSignIn, refreshTokens, revokeToken, signInWithShortPair, startPkceSignIn, type PkceDeps } from './pkce';

export interface Session {
  idToken: string | null;
  error: string | null;
  restoring: boolean;
  signIn(): void;
  signInWithPassword(username: string, password: string): Promise<void>;
  signOut(): void;
  renew(): Promise<string | null>;
}

export const REFRESH_KEY = 'ceap.refresh';
export const ID_KEY = 'ceap.id';

const SessionContext = createContext<Session | null>(null);

interface SessionProviderProps {
  config: AppConfig;
  children: ReactNode;
  deps?: PkceDeps;
  initialToken?: string | null;
}

type SetToken = (token: string | null) => void;

function readKeptToken(deps: PkceDeps, initialToken: string | null): string | null {
  if (initialToken) return initialToken;
  const kept = deps.storage.getItem(ID_KEY);
  if (!kept || !deps.persistent.getItem(REFRESH_KEY)) return null;
  const delay = computeRenewDelay(kept, Date.now());
  return delay !== null && delay > 0 ? kept : null;
}

function useKeptToken(deps: PkceDeps, initialToken: string | null): [string | null, SetToken] {
  const [idToken, setState] = useState<string | null>(() => readKeptToken(deps, initialToken));
  const setIdToken = useCallback<SetToken>((token) => {
    if (token) deps.storage.setItem(ID_KEY, token);
    else deps.storage.removeItem(ID_KEY);
    setState(token);
  }, [deps]);
  return [idToken, setIdToken];
}

function canRestore(config: AppConfig, deps: PkceDeps, initialToken: string | null): boolean {
  if (config.demo || initialToken || window.location.pathname === '/callback') return false;
  return deps.persistent.getItem(REFRESH_KEY) !== null;
}

function useRenew(config: AppConfig, deps: PkceDeps, setIdToken: SetToken): () => Promise<string | null> {
  const inFlight = useRef<Promise<string | null> | null>(null);
  return useCallback(() => {
    const stored = deps.persistent.getItem(REFRESH_KEY);
    if (inFlight.current) return inFlight.current;
    if (!stored) return Promise.resolve(null);
    inFlight.current = refreshTokens(config, stored, deps.fetchFn)
      .then((tokens) => {
        setIdToken(tokens.idToken);
        return tokens.idToken;
      })
      .catch(() => {
        deps.persistent.removeItem(REFRESH_KEY);
        setIdToken(null);
        return null;
      })
      .finally(() => {
        inFlight.current = null;
      });
    return inFlight.current;
  }, [config, deps, setIdToken]);
}

function useCallbackPage(config: AppConfig, deps: PkceDeps, setIdToken: SetToken, setError: (e: string) => void): void {
  useEffect(() => {
    const url = new URL(window.location.href);
    if (config.demo || url.pathname !== '/callback') return;
    finishPkceSignIn(config, url, deps)
      .then((tokens) => {
        if (tokens.refreshToken) deps.persistent.setItem(REFRESH_KEY, tokens.refreshToken);
        setIdToken(tokens.idToken);
        window.history.replaceState(null, '', '/');
      })
      .catch((err: Error) => setError(err.message));
  }, [config, deps, setIdToken, setError]);
}

function useScheduledRenewal(idToken: string | null, renew: () => Promise<string | null>): void {
  useEffect(() => {
    const delay = idToken ? computeRenewDelay(idToken, Date.now()) : null;
    if (delay === null) return;
    const timer = setTimeout(() => void renew(), delay);
    return () => clearTimeout(timer);
  }, [idToken, renew]);
}

async function passwordSignIn(config: AppConfig, deps: PkceDeps, username: string, password: string, setIdToken: SetToken): Promise<void> {
  const tokens = await signInWithShortPair(config.apiUrl, username, password, deps.fetchFn);
  if (tokens.refreshToken) deps.persistent.setItem(REFRESH_KEY, tokens.refreshToken);
  setIdToken(tokens.idToken);
}

async function endSession(config: AppConfig, deps: PkceDeps): Promise<void> {
  const stored = deps.persistent.getItem(REFRESH_KEY);
  deps.persistent.removeItem(REFRESH_KEY);
  if (stored) await revokeToken(config, stored, deps.fetchFn).catch(() => undefined);
  deps.navigate(buildLogoutUrl(config));
}

export function SessionProvider({ config, children, deps: given, initialToken = null }: SessionProviderProps) {
  const [deps] = useState(() => given ?? browserPkceDeps());
  const [idToken, setIdToken] = useKeptToken(deps, initialToken);
  const [error, setError] = useState<string | null>(null);
  const [restoring, setRestoring] = useState(() => canRestore(config, deps, idToken));
  const renew = useRenew(config, deps, setIdToken);
  useCallbackPage(config, deps, setIdToken, setError);
  useScheduledRenewal(idToken, renew);
  const restoreOnce = useRef(restoring);
  useEffect(() => {
    if (!restoreOnce.current) return;
    restoreOnce.current = false;
    void renew().finally(() => setRestoring(false));
  }, [renew]);
  const session = useMemo<Session>(
    () => ({
      idToken,
      error,
      restoring,
      renew,
      signIn: () => void startPkceSignIn(config, deps),
      signInWithPassword: (username, password) => {
        setError(null);
        return passwordSignIn(config, deps, username, password, setIdToken).catch((err: Error) => setError(err.message));
      },
      signOut: () => {
        setIdToken(null);
        void endSession(config, deps);
      },
    }),
    [idToken, error, restoring, renew, config, deps],
  );
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error('useSession needs a SessionProvider');
  return session;
}
