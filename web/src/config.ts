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

export function buildConsoleUrl(region: string | undefined, execution: string, job?: string): string | undefined {
  if (!region || !execution) return undefined;
  if (execution.startsWith('arn:aws:states:')) {
    return `https://${region}.console.aws.amazon.com/states/home?region=${region}#/v2/executions/details/${encodeURIComponent(execution)}`;
  }
  if (job && execution.startsWith('jr_')) {
    return `https://${region}.console.aws.amazon.com/gluestudio/home?region=${region}#/job/${encodeURIComponent(job)}/run/${encodeURIComponent(execution)}`;
  }
  return undefined;
}
