import { Link } from 'react-router-dom';
import { useApps, useProgramIds } from '../api/queries';
import type { components } from '../api/schema';
import { findTemplateUsers, listCategories } from '../lib/apps';
import { readableName } from '../lib/words';
import { story, type Pack } from '../content/story';
import { Chip } from '../ui/Chip';
import { Icon, type IconName } from '../ui/Icon';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { Tabs, useTab } from '../ui/Tabs';

type AppSummary = components['schemas']['AppSummary'];

const ICONS: Record<string, IconName> = { Templates: 'programs', 'Ask people': 'person', 'Data connector': 'link', Actions: 'bolt' };

export function AppAvatar({ categories }: { categories: string[] }) {
  return <span className="avatar"><Icon name={ICONS[categories[0]] ?? 'apps'} /></span>;
}

export function installLabel(app: AppSummary): string {
  if (!app.installed) return 'Not installed';
  return app.installedByDefault ? 'Installed by default' : 'Installed';
}

export function describeInstall(app: AppSummary, users: string[]): string {
  if (app.installed && app.installedByDefault) return 'Installed by default. CEAP turned it on for this stage.';
  if (app.installed) return users.length > 0 ? `Installed. Used by ${users.map(readableName).join(', ')}.` : 'Installed.';
  if (users.length > 0) return `Not installed. ${users.map(readableName).join(', ')} came from it earlier and still ${users.length === 1 ? 'works' : 'work'}.`;
  return 'Not installed.';
}

function AppCard({ app, programIds }: { app: AppSummary; programIds: string[] }) {
  const categories = listCategories(app.provides);
  const users = findTemplateUsers(app.provides.templates, programIds);
  return (
    <li aria-label={app.id}>
      <Link to={`/apps/${app.id}`} className="card-link">
        <Card variant="elevated">
          <div className="toolbar"><AppAvatar categories={categories} /><h3>{readableName(app.id)}</h3></div>
          <p>{app.summary}</p>
          <div className="chip-row">
            {categories.map((c) => <Chip key={c}>{c}</Chip>)}
            <Chip tone={app.installed ? 'success' : 'neutral'}>{installLabel(app)}</Chip>
          </div>
          <p className="muted">{describeInstall(app, users)}</p>
          {app.costPerRun && <p className="muted">Cost per run: {app.costPerRun}</p>}
        </Card>
      </Link>
    </li>
  );
}

const TABS = [{ id: 'packs', label: 'By question' }, { id: 'all', label: 'All apps' }];

function PackSection({ pack, apps, programIds }: { pack: Pack; apps: AppSummary[]; programIds: string[] }) {
  const members = apps.filter((a) => pack.apps.includes(a.id));
  return (
    <section aria-label={pack.title} className="pack">
      <h2 className="section-title">{pack.comingSoon ? `${pack.title} (coming soon)` : pack.title}</h2>
      <p>{pack.question}</p>
      <p className="muted">Needs: {pack.needs} {pack.wont}</p>
      {members.length > 0 && <ul aria-label={`${pack.title} apps`} className="card-grid">{members.map((a) => <AppCard key={a.id} app={a} programIds={programIds} />)}</ul>}
    </section>
  );
}

function AppList({ apps, programIds, tab }: { apps: AppSummary[]; programIds: string[]; tab: string }) {
  if (tab === 'packs') return <div role="tabpanel" id="panel-packs">{story.packs.map((p) => <PackSection key={p.id} pack={p} apps={apps} programIds={programIds} />)}</div>;
  return <ul aria-label="Apps" id="panel-all" className="card-grid">{apps.map((a) => <AppCard key={a.id} app={a} programIds={programIds} />)}</ul>;
}

export function AppsPage() {
  const apps = useApps();
  const { ids } = useProgramIds();
  const [tab, setTab] = useTab(TABS);
  return (
    <div className="page">
      <PageHeader title="Apps" subtitle="Apps add ready-made programs, ways to ask people, data connectors and actions. Installing one changes no program; you turn it on per program." />
      <Tabs tabs={TABS} current={tab} onSelect={setTab} label="Group apps" />
      {apps.isPending && <Skeleton />}
      {apps.isError && <ErrorState error={apps.error} onRetry={() => void apps.refetch()} />}
      {apps.data && apps.data.items.length === 0 && <EmptyState icon="apps" title="No apps" text="The catalog has no apps." />}
      {apps.data && apps.data.items.length > 0 && <AppList apps={apps.data.items} programIds={ids} tab={tab} />}
    </div>
  );
}
