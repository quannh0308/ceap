import { HeroStory } from '../components/welcome/HeroStory';
import { PackStrip, SafeStrip } from '../components/welcome/PackStrip';
import { ProofTiles } from '../components/welcome/ProofTiles';
import '../components/welcome/welcome.css';
import { story } from '../content/story';
import { Button } from '../ui/Button';
import { Logo } from '../ui/Logo';

const demoUrl = 'https://github.com/quannh0308/ceap#try-it';

export function Welcome({ onSignIn, error }: { onSignIn: () => void; error?: string | null }) {
  const w = story.welcome;
  return (
    <main className="wl">
      <section className="wl-hero" aria-labelledby="wl-headline">
        <div className="wl-pitch">
          <Logo size={56} className="wl-logo" />
          <h1 id="wl-headline" className="wl-headline">{w.headline}</h1>
          <p className="wl-sub">{w.sub}</p>
          {error && <p role="alert">{error}</p>}
          <div className="wl-actions">
            <Button onClick={onSignIn}>Sign in</Button>
            <a className="btn btn-outlined" href={demoUrl}>Try the demo</a>
          </div>
          <p className="wl-muted wl-note">{w.demoNote}</p>
        </div>
        <HeroStory hero={w.hero} />
      </section>
      <section aria-labelledby="wl-proof">
        <h2 id="wl-proof" className="wl-h2">Measured on real runs</h2>
        <ProofTiles tiles={w.tiles} />
      </section>
      <section aria-labelledby="wl-packs">
        <h2 id="wl-packs" className="wl-h2">Pick a use case</h2>
        <PackStrip packs={story.packs} />
      </section>
      <section aria-labelledby="wl-safe">
        <h2 id="wl-safe" className="wl-h2">Safe by design</h2>
        <SafeStrip facts={story.safe} />
      </section>
    </main>
  );
}
