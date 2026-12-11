import { Link } from 'react-router-dom';
import { readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Card } from '../ui/Surfaces';

export function NotRunCard({ id, title, detail }: { id: string; title: string; detail?: string }) {
  return (
    <li>
      <Card variant="elevated">
        <h3><Link to={`/programs/${id}`} className="title-link">{title}</Link></h3>
        <p className="muted">{detail ?? readableName(id)}</p>
        <p>Not run yet</p>
        <LinkButton to={`/programs/${id}?tab=runs`} variant="text" icon="chevron">Start a practice run</LinkButton>
      </Card>
    </li>
  );
}
