import { useQuery } from '@tanstack/react-query';
import { Outlet } from 'react-router-dom';
import { useProgramList, useSignedIn } from '../api/queries';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import { useSession } from '../auth/session';
import { AppShell } from '../ui/AppShell';
import { Button } from '../ui/Button';
import { Skeleton } from '../ui/Surfaces';
import { Welcome } from '../pages/Welcome';
import { BankTour } from './BankTour';
import { useProposals } from '../pages/Proposal';
import { GoTo } from '../pages/work/GoTo';
import { UnitPicker } from './UnitPicker';
import { UnitReachNote } from './UnitReachNote';
import { useUnit } from '../lib/unit';
import { SourceProvider } from '../pages/work/SourcePanel';
import { useMemos } from '../pages/work/docQueries';
import { useGlobalPageTiming } from '../pages/data/pageTiming';
import { HomeReadsProvider } from '../pages/work/homeReads';

export const DEV_SIGN_IN_STAGE = 'dev';

function SignIn() {
  const config = useAppConfig();
  const { signIn, signInWithPassword, error } = useSession();
  const shortPair = config.stage === DEV_SIGN_IN_STAGE && !config.demo;
  return <Welcome onSignIn={signIn} onPasswordSignIn={shortPair ? signInWithPassword : undefined} error={error} />;
}

function Account() {
  const config = useAppConfig();
  const { idToken, signOut } = useSession();
  if (!idToken || config.demo) return null;
  return <Button variant="text" onClick={signOut}>Sign out</Button>;
}

function itemsOf<T>(list?: { items: T[] }): T[] {
  return list?.items ?? [];
}

export function keepPositive(counts: Record<string, number>): Record<string, number> {
  return Object.fromEntries(Object.entries(counts).filter(([, n]) => n > 0));
}

/** BADGE_MS is how long the side menu keeps the counts that cover every family and model; the server's stored copy is
 * at most as old, and a write ends it. */
export const BADGE_MS = 300_000;

/** useWideBadges reads the counts over every family and model in one call, as part of the page's own load. */
function useWideBadges(unit?: string) {
  const api = useApi();
  const enabled = useSignedIn();
  return useQuery({
    queryKey: ['badges', unit ?? ''], enabled, staleTime: BADGE_MS,
    queryFn: async () => readData(await api.GET('/badges', { params: { query: unit ? { unit } : {} } })),
  });
}

export function useBadges(): Record<string, number> {
  const unit = useUnit();
  const programs = itemsOf(useProgramList(unit).data);
  const proposals = itemsOf(useProposals(unit).data);
  const memos = itemsOf(useMemos(unit).data);
  const wide = useWideBadges(unit).data;
  return keepPositive({
    '/': proposals.filter((p) => p.status === 'open').length,
    '/data': wide?.data ?? 0,
    '/programs': programs.filter((p) => p.lastRunStatus === 'awaiting_approval').length,
    '/reports': memos.filter((m) => m.state !== 'decided').length,
    '/models': wide?.models ?? 0,
  });
}

function GlobalPageTiming() {
  useGlobalPageTiming();
  return null;
}

function Shell() {
  const config = useAppConfig();
  return (
    <SourceProvider>
      <GlobalPageTiming />
      <AppShell demo={config.demo} account={<Account />} unit={<UnitPicker />} search={<GoTo />} badges={useBadges()}>
        {config.demo && <BankTour />}
        <UnitReachNote />
        <Outlet />
      </AppShell>
    </SourceProvider>
  );
}

export function Layout() {
  const { idToken, restoring, error } = useSession();
  if (restoring) return <div className="sign-in"><Skeleton label="Signing you in" /></div>;
  if (!idToken && window.location.pathname === '/callback' && !error) return <div className="sign-in"><Skeleton label="Signing you in" /></div>;
  if (!idToken) return <SignIn />;
  return <HomeReadsProvider><Shell /></HomeReadsProvider>;
}
