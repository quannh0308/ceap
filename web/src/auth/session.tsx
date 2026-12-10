import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import type { AppConfig } from '../config';
import { browserPkceDeps, finishPkceSignIn, startPkceSignIn, type PkceDeps } from './pkce';

export interface Session {
  idToken: string | null;
  error: string | null;
  signIn(): void;
  signOut(): void;
}

const SessionContext = createContext<Session | null>(null);

interface SessionProviderProps {
  config: AppConfig;
  children: ReactNode;
  deps?: PkceDeps;
  initialToken?: string | null;
}

export function SessionProvider({ config, children, deps = browserPkceDeps(), initialToken = null }: SessionProviderProps) {
  const [idToken, setIdToken] = useState<string | null>(initialToken);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const url = new URL(window.location.href);
    if (config.demo || url.pathname !== '/callback') return;
    finishPkceSignIn(config, url, deps)
      .then((tokens) => {
        setIdToken(tokens.idToken);
        window.history.replaceState(null, '', '/');
      })
      .catch((err: Error) => setError(err.message));
  }, [config, deps]);
  const session = useMemo<Session>(
    () => ({
      idToken,
      error,
      signIn: () => void startPkceSignIn(config, deps),
      signOut: () => setIdToken(null),
    }),
    [idToken, error, config, deps],
  );
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error('useSession needs a SessionProvider');
  return session;
}
