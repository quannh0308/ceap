import datasetImg from '../../../docs/images/gui/dataset.png';
import runImg from '../../../docs/images/gui/run.png';
import overviewImg from '../../../docs/images/gui/program-overview.png';
import { sourceUrl, story, type Sourced } from '../content/story';
import { Button } from '../ui/Button';
import { Card } from '../ui/Surfaces';

const images: Record<string, string> = { 'dataset.png': datasetImg, 'run.png': runImg, 'program-overview.png': overviewImg };
const demoUrl = 'https://github.com/quannh0308/ceap#try-it';

function SourcedList({ items }: { items: Sourced[] }) {
  return (
    <ul className="welcome-list">
      {items.map((i) => (
        <li key={i.text}>
          {i.text} <a href={sourceUrl(i.source)}>Source</a>
        </li>
      ))}
    </ul>
  );
}

function Steps() {
  return (
    <div className="welcome-grid">
      {story.steps.map((s, i) => (
        <Card key={s.title} title={`${i + 1}. ${s.title}`}>
          <img className="welcome-shot" src={images[s.image]} alt={s.title} />
          <p>{s.text}</p>
        </Card>
      ))}
    </div>
  );
}

function Packs() {
  return (
    <div className="welcome-grid">
      {story.packs.map((p) => (
        <Card key={p.id} title={p.comingSoon ? `${p.title} (coming soon)` : p.title}>
          <p>{p.question}</p>
          <p className="welcome-muted">Needs: {p.needs}</p>
          <p className="welcome-muted">{p.wont}</p>
        </Card>
      ))}
    </div>
  );
}

export function Welcome({ onSignIn, error }: { onSignIn: () => void; error?: string | null }) {
  return (
    <main className="welcome">
      <section className="welcome-hero" aria-label="What CEAP does">
        <h1 className="welcome-headline">{story.headline}</h1>
        <p className="welcome-where">{story.where}</p>
        {error && <p role="alert">{error}</p>}
        <div className="welcome-actions">
          <Button onClick={onSignIn}>Sign in</Button>
          <a className="btn btn-outlined" href={demoUrl}>Try the demo</a>
        </div>
        <p className="welcome-muted">The demo runs on your laptop with demo data and needs no AWS account.</p>
      </section>
      <h2 className="section-title">How it works</h2>
      <Steps />
      <h2 className="section-title">Measured on real runs</h2>
      <SourcedList items={story.proof} />
      <h2 className="section-title">Use case packs</h2>
      <Packs />
      <h2 className="section-title">Safe by design</h2>
      <SourcedList items={story.safe} />
    </main>
  );
}
