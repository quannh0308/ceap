import { HeroStory } from '../components/welcome/HeroStory';
import { PackStrip, SafeStrip } from '../components/welcome/PackStrip';
import { ProofTiles } from '../components/welcome/ProofTiles';
import { StepStrip } from '../components/welcome/StepStrip';
import { useState, type FormEvent } from 'react';
import '../components/welcome/welcome.css';
import { story } from '../content/story';
import { Button } from '../ui/Button';
import { Logo } from '../ui/Logo';

const demoUrl = 'https://github.com/quannh0308/ceap#try-it';

type PasswordSignIn = (username: string, password: string) => Promise<void>;

interface WelcomeProps {
  onSignIn: () => void;
  onPasswordSignIn?: PasswordSignIn;
  error?: string | null;
}

function DevSignIn({ onPasswordSignIn }: { onPasswordSignIn: PasswordSignIn }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    void onPasswordSignIn(username, password).finally(() => setBusy(false));
  };
  return (
    <form className="wl-dev-signin" aria-label="Dev sign-in" onSubmit={submit}>
      <label className="field">User<input name="username" autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} required /></label>
      <label className="field">Password<input name="password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required /></label>
      <Button type="submit" disabled={busy}>Sign in with password</Button>
    </form>
  );
}

export function Welcome({ onSignIn, onPasswordSignIn, error }: WelcomeProps) {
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
            {onPasswordSignIn
              ? <Button variant="outlined" onClick={onSignIn}>Sign in with email</Button>
              : <Button onClick={onSignIn}>Sign in</Button>}
            <a className="btn btn-outlined" href={demoUrl}>Try the demo</a>
          </div>
          <p className="wl-muted wl-note">{w.demoNote}</p>
          {onPasswordSignIn && <DevSignIn onPasswordSignIn={onPasswordSignIn} />}
        </div>
        <HeroStory hero={w.hero} />
      </section>
      <section aria-label="How CEAP works">
        <StepStrip steps={story.steps} />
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
