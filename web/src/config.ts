export interface AppConfig {
  stage: string;
  apiUrl: string;
  clientId: string;
  hostedUiDomain: string;
  redirectUri: string;
  demo?: boolean;
  pollMs?: number;
}

export async function loadConfig(fetchFn: typeof fetch = fetch): Promise<AppConfig> {
  const response = await fetchFn('/config.json');
  if (!response.ok) throw new Error(`load config: ${response.status}`);
  return (await response.json()) as AppConfig;
}
