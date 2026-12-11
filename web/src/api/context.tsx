import { createContext, useContext, useMemo, useRef, type ReactNode } from 'react';
import { useSession } from '../auth/session';
import type { AppConfig } from '../config';
import { createApiClient, type ApiClient } from './client';

const ApiContext = createContext<{ client: ApiClient; config: AppConfig } | null>(null);

export function ApiProvider({ config, children }: { config: AppConfig; children: ReactNode }) {
  const { idToken, renew } = useSession();
  const tokenRef = useRef(idToken);
  tokenRef.current = idToken;
  const renewRef = useRef(renew);
  renewRef.current = renew;
  const value = useMemo(
    () => ({ client: createApiClient(config.apiUrl, () => tokenRef.current, () => renewRef.current()), config }),
    [config],
  );
  return <ApiContext.Provider value={value}>{children}</ApiContext.Provider>;
}

export function useApi(): ApiClient {
  const value = useContext(ApiContext);
  if (!value) throw new Error('useApi needs an ApiProvider');
  return value.client;
}

export function useAppConfig(): AppConfig {
  const value = useContext(ApiContext);
  if (!value) throw new Error('useAppConfig needs an ApiProvider');
  return value.config;
}
