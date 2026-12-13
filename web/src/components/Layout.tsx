import { Outlet } from 'react-router-dom';
import { useAppConfig } from '../api/context';
import { useSession } from '../auth/session';
import { AppShell } from '../ui/AppShell';
import { Button } from '../ui/Button';
import { Skeleton } from '../ui/Surfaces';
import { Welcome } from '../pages/Welcome';
import { BankTour } from './BankTour';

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

export function Layout() {
  const config = useAppConfig();
  const { idToken, restoring, error } = useSession();
  if (restoring) return <div className="sign-in"><Skeleton label="Signing you in" /></div>;
  if (!idToken && window.location.pathname === '/callback' && !error) return <div className="sign-in"><Skeleton label="Signing you in" /></div>;
  if (!idToken) return <SignIn />;
  return (
    <AppShell demo={config.demo} account={<Account />}>
      {config.demo && <BankTour />}
      <Outlet />
    </AppShell>
  );
}
