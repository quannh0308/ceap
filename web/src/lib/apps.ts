import type { components } from '../api/schema';

type AppPermission = components['schemas']['AppPermission'];
type AppProvides = components['schemas']['AppProvides'];
type AppSummary = components['schemas']['AppSummary'];

export function describePermission(p: AppPermission, appId: string, stage: string): string {
  if (p.secrets === 'own') return `Reads its own secrets, stored under ceap/${stage}/app/${appId}/.`;
  if (p.network && p.network.length > 0) return `Calls these internet hosts: ${p.network.join(', ')}.`;
  return 'Needs no extra access.';
}

export function describePermissions(list: AppPermission[], appId: string, stage: string): string[] {
  if (list.length === 0) return ['Needs no extra access: it runs inside CEAP with no code of its own.'];
  return list.map((p) => describePermission(p, appId, stage));
}

const PROVIDE_LABELS: [keyof AppProvides, string][] = [
  ['templates', 'Program templates'],
  ['channels', 'Ask or send channels'],
  ['methods', 'Methods'],
  ['connectors', 'Data connectors'],
  ['models', 'Models'],
  ['panels', 'Panels'],
];

export function describeProvides(p: AppProvides): string[] {
  return PROVIDE_LABELS.filter(([key]) => p[key].length > 0).map(([key, label]) => `${label}: ${p[key].join(', ')}`);
}

const RUNTIME_LABELS: Record<AppSummary['runtime'], string> = {
  declarative: 'No code (templates only)',
  lambda: 'Runs its own function in your account',
  external: 'Calls a service outside your account',
};

export function describeRuntime(runtime: AppSummary['runtime']): string {
  return RUNTIME_LABELS[runtime];
}

export function listInstalledTemplates(apps: AppSummary[]): string[] {
  return apps.filter((a) => a.installed).flatMap((a) => a.provides.templates);
}
