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
import { SOON_MS, useSoon } from '../lib/soon';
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

export function useBadges(): Record<string, number> {
  const unit = useUnit();
  const programs = itemsOf(useProgramList(unit).data);
  const proposals = itemsOf(useProposals(unit).data);
  const dataProposals = useOpenDataProposals(unit);
  const memos = itemsOf(useMemos(unit).data);
  const models = itemsOf(useModels(unit, false, useSoon(SOON_MS * 2)).data);
  return keepPositive({
    '/': proposals.filter((p) => p.status === 'open').length,
    '/data': dataProposals,
    '/programs': programs.filter((p) => p.lastRunStatus === 'awaiting_approval').length,
    '/reports': memos.filter((m) => m.state !== 'decided').length,
    '/models': models.filter((m) => m.health.state === 'attention').length,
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
