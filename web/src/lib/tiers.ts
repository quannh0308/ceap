import type { components } from '../api/schema';
import { count } from './format';
import { readableName } from './words';

type Tiers = components['schemas']['ValueTiers'];

export interface TemplateChoice {
  name: string;
  title: string;
  note: string;
}

const PLAIN = 'A ready-made program from an installed app.';

export function pickTemplates(templates: string[], tiers?: Tiers): TemplateChoice[] {
  const byTemplate = new Map((tiers?.tiers ?? []).filter((t) => t.template).map((t) => [t.template ?? '', t]));
  const fits = templates.filter((t) => !t.startsWith('customer-value') || byTemplate.has(t));
  const choices = fits.map((name) => {
    const tier = byTemplate.get(name);
    if (!tier) return { name, title: readableName(name), note: PLAIN };
    return { name, title: tier.title ?? readableName(name), note: `${count(tier.customers)} customers in this data. Hands the list to your campaign tool every week.` };
  });
  return [...choices.filter((c) => c.note !== PLAIN), ...choices.filter((c) => c.note === PLAIN)];
}
