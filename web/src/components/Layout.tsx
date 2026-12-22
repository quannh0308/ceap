import { useEffect, useState } from 'react';
import { useIsFetching } from '@tanstack/react-query';
import { Outlet } from 'react-router-dom';
import { useProgramList } from '../api/queries';
import { useAppConfig } from '../api/context';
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
import { useModels, useMemos } from '../pages/work/docQueries';
import { useOpenDataProposals } from '../pages/work/HomeViews';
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

/** BADGE_MS is how long the side menu keeps the counts that read every family or every model. */
export const BADGE_MS = 300_000;
const BADGE_KEY = 'ceap.badges';

interface StoredBadges { unit: string; at: number; data: number; models: number }

/** readStoredBadges are the counts the side menu read over every family and model in the last BADGE_MS, if any. */
export function readStoredBadges(unit: string, now: number, store: Pick<Storage, 'getItem'> | undefined = globalThis.sessionStorage): StoredBadges | undefined {
  try {
    const b = JSON.parse(store?.getItem(BADGE_KEY) ?? 'null') as StoredBadges | null;
    return b && b.unit === unit && now - b.at < BADGE_MS ? b : undefined;
  } catch {
    return undefined;
  }
}

/** useIdleOnce is true once the page's own reads are done, so the side menu's wide reads never slow a page. */
function useIdleOnce(): boolean {
  const fetching = useIsFetching();
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    if (idle || fetching > 0) return undefined;
    const t = setTimeout(() => setIdle(true), 300);
    return () => clearTimeout(t);
  }, [fetching, idle]);
  return idle;
}

export function useBadges(): Record<string, number> {
  const unit = useUnit();
  const key = unit ?? '';
  const stored = readStoredBadges(key, Date.now());
  const wide = useIdleOnce() && stored === undefined;
  const programs = itemsOf(useProgramList(unit).data);
  const proposals = itemsOf(useProposals(unit).data);
  const dataProposals = useOpenDataProposals(unit, wide);
  const memos = itemsOf(useMemos(unit).data);
  const modelList = useModels(unit, false, wide);
  const attention = itemsOf(modelList.data).filter((m) => m.health.state === 'attention').length;
  useEffect(() => {
    if (wide && dataProposals.done && modelList.isSuccess) {
      globalThis.sessionStorage?.setItem(BADGE_KEY, JSON.stringify({ unit: key, at: Date.now(), data: dataProposals.count, models: attention }));
    }
  }, [wide, dataProposals.done, dataProposals.count, modelList.isSuccess, attention, key]);
  return keepPositive({
    '/': proposals.filter((p) => p.status === 'open').length,
    '/data': stored?.data ?? dataProposals.count,
    '/programs': programs.filter((p) => p.lastRunStatus === 'awaiting_approval').length,
    '/reports': memos.filter((m) => m.state !== 'decided').length,
    '/models': stored?.models ?? attention,
  });
}

function Shell() {
  const config = useAppConfig();
  return (
    <SourceProvider>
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
