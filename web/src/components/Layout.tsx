import { Outlet } from 'react-router-dom';
import { useAppConfig } from '../api/context';
import { useSession } from '../auth/session';
import { AppShell } from '../ui/AppShell';
import { Button } from '../ui/Button';
import { Card, Skeleton } from '../ui/Surfaces';

function SignIn() {
  const { signIn, error } = useSession();
  return (
    <div className="sign-in">
      <Card title="Sign in to CEAP" variant="elevated">
        <p>CEAP finds missing or wrong values in your data and fixes each one with the cheapest action that works.</p>
        {error && <p role="alert">{error}</p>}
        <Button onClick={signIn}>Sign in</Button>
      </Card>
    </div>
  );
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
      <Outlet />
    </AppShell>
  );
}
