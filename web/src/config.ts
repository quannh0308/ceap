export interface AppConfig {
  stage: string;
  apiUrl: string;
  clientId: string;
  hostedUiDomain: string;
  redirectUri: string;
  region?: string;
  runMachineArn?: string;
  demo?: boolean;
  pollMs?: number;
}

export async function loadConfig(fetchFn: typeof fetch = fetch): Promise<AppConfig> {
  const response = await fetchFn('/config.json');
  if (!response.ok) throw new Error(`load config: ${response.status}`);
  return (await response.json()) as AppConfig;
}

export function buildTraceUrl(config: Pick<AppConfig, 'region' | 'runMachineArn'>, runId: string): string | undefined {
  if (!config.region || !config.runMachineArn) return undefined;
  const execution = `${config.runMachineArn.replace(':stateMachine:', ':execution:')}:${runId}`;
  return `https://${config.region}.console.aws.amazon.com/states/home?region=${config.region}#/v2/executions/details/${encodeURIComponent(execution)}`;
}
