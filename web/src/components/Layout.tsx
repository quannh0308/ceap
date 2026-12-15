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
import { SourceProvider } from '../pages/work/SourcePanel';

function SignIn() {
  const { signIn, error } = useSession();
  return <Welcome onSignIn={signIn} error={error} />;
}

function Account() {
  const config = useAppConfig();
  const { idToken, signOut } = useSession();
  if (!idToken || config.demo) return null;
  return <Button variant="text" onClick={signOut}>Sign out</Button>;
}

export function useBadges(): Record<string, number> {
  const programs = useProgramList().data?.items ?? [];
  const proposals = useProposals().data?.items ?? [];
  const waiting = programs.filter((p) => p.lastRunStatus === 'awaiting_approval').length + proposals.filter((p) => p.status === 'open').length;
  return waiting > 0 ? { '/programs': waiting } : {};
}

function Shell() {
  const config = useAppConfig();
  return (
    <SourceProvider>
      <AppShell demo={config.demo} account={<Account />} search={<GoTo />} badges={useBadges()}>
        {config.demo && <BankTour />}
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
  return <Shell />;
}
