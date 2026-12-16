import { Link, useLocation } from 'react-router-dom';
import { PageHeader } from '../ui/Surfaces';

export function NotFound() {
  const { pathname } = useLocation();
  return (
    <div className="page">
      <PageHeader title="No page at this address" subtitle={pathname} />
      <p>CEAP has no page at {pathname}. A dataset&apos;s pipeline is under Data: open the dataset, then Pipeline.</p>
      <p><Link to="/">Home</Link> · <Link to="/data">Data</Link> · <Link to="/models">Models</Link></p>
    </div>
  );
}
