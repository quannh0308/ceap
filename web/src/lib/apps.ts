import type { components } from '../api/schema';
import { readableName } from './words';

type AppPermission = components['schemas']['AppPermission'];
type AppProvides = components['schemas']['AppProvides'];
type AppSummary = components['schemas']['AppSummary'];

export function describePermission(p: AppPermission, appId: string, stage: string): string {
  if (p.secrets === 'own') return `Keeps its own secrets, such as a token, in your secret store (ceap/${stage}/app/${appId}/).`;
  if (p.network && p.network.length > 0) return `Talks to these internet sites: ${p.network.join(', ')}.`;
  if (p.bedrock && p.bedrock.length > 0) return `Calls only these AI models in your account: ${p.bedrock.join(', ')}.`;
  if (p.vectors === 'own') return 'Keeps its own search index of your reference text in your account.';
  return 'Needs no extra access.';
}

export function describePermissions(list: AppPermission[], appId: string, stage: string): string[] {
  if (list.length === 0) return ['Needs no extra access: it runs inside CEAP with no code of its own.'];
  return list.map((p) => describePermission(p, appId, stage));
}

const PROVIDE_LABELS: [keyof AppProvides, string, string][] = [
  ['templates', 'Ready-made programs', 'Templates'],
  ['channels', 'Ways to ask people', 'Ask people'],
  ['methods', 'Actions', 'Actions'],
  ['connectors', 'Data connectors', 'Data connector'],
  ['models', 'Models', 'Models'],
  ['panels', 'Panels', 'Panels'],
];

function readPart(name: string): string {
  return readableName(name.includes('/') ? name.split('/')[1] : name);
}

export function describeProvides(p: AppProvides): string[] {
  return PROVIDE_LABELS.filter(([key]) => p[key].length > 0).map(([key, text]) => `${text}: ${p[key].map(readPart).join(', ')}`);
}

export function listCategories(p: AppProvides): string[] {
  return PROVIDE_LABELS.filter(([key]) => p[key].length > 0).map(([, , category]) => category);
}

const RUNTIME_LABELS: Record<AppSummary['runtime'], string> = {
  declarative: 'No code of its own',
  lambda: 'Runs its own small function in your cloud account',
  external: 'Calls a service outside your cloud account',
};

export function describeRuntime(runtime: AppSummary['runtime']): string {
  return RUNTIME_LABELS[runtime];
}

export function listInstalledTemplates(apps: AppSummary[]): string[] {
  return apps.filter((a) => a.installed).flatMap((a) => a.provides.templates);
}

export function findTemplateUsers(templates: string[], programIds: string[]): string[] {
  return programIds.filter((id) => templates.some((t) => id === t || id.startsWith(`${t}-`)));
}
