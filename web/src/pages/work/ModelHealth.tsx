import { Link, useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Chip, type Tone } from '../../ui/Chip';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { OwnerLine } from '../../components/OwnerLine';
import { HEALTH_WORDS } from './docQueries';
import { DRIFT_WORDS, PSI_DRIFTED, PSI_WATCH, scaleOf, share, useModelHealth, type HealthFeature, type ModelHealth, type ShadowPoint } from './healthQueries';
import { sourceUrl } from '../../content/story';
import { PinnedValue, SourceButton, useOpenSource } from './SourcePanel';
import { type StepCard } from './queries';
import { plainHealth } from './ModelsPage';
import { familyName, readableName } from '../../lib/words';

function replayWords(replay: string): string {
  if (/^planted: a test copy/.test(replay)) return plainHealth(replay.slice('planted: '.length));
  return plainHealth(replay.replace(/^planted: /, 'a test shift CEAP added on purpose: ').replace(/^planted$/, 'a test shift CEAP added on purpose'));
}

const HEALTH_TONES: Record<string, Tone> = { healthy: 'success', watch: 'warning', attention: 'error', not_monitored: 'neutral' };
const DRIFT_TONES: Record<string, Tone> = { stable: 'neutral', watch: 'warning', drifted: 'error' };
const STEP_TONES: Record<string, Tone> = { done: 'success', attention: 'warning', not_run: 'neutral' };
const STEP_WORDS: Record<string, string> = { done: 'Done', attention: 'Found something', not_run: 'Not run' };

function StepLink({ link }: { link?: string }) {
  if (!link) return null;
  if (link.startsWith('#')) return <a href={link} className="text-link">Details</a>;
  if (link.startsWith('/')) return <Link to={link} className="text-link">Open</Link>;
  return null;
}

function StepView({ card }: { card: StepCard }) {
  return (
    <li className={`step-card step-${card.state}`}>
      <div className="step-head">
        <span className="step-number" aria-hidden="true">{card.number}</span>
        <h3 className="step-name" aria-label={`Step ${card.number}: ${card.name}`}>{card.name}</h3>
      </div>
      <p className="step-does muted">{card.does}</p>
      <p className="step-text">{plainHealth(card.text)}</p>
      {card.next && <p className="step-next"><strong>Next:</strong> {plainHealth(card.next)}</p>}
      <div className="step-foot"><Chip tone={STEP_TONES[card.state] ?? 'neutral'}>{STEP_WORDS[card.state] ?? card.state}</Chip> <StepLink link={card.link} /></div>
    </li>
  );
}

function Score({ value, pin, label }: { value: number; pin: string; label: string }) {
  const open = useOpenSource();
  const text = value.toFixed(3);
  return <button type="button" className="pin-value" onClick={() => open(pin)} aria-label={`${label} ${text}: show the source`}>{text}</button>;
}

function at(v: number, scale: number): string {
  return `${Math.min(100, (100 * v) / scale)}%`;
}

function DriftRow({ f, scale }: { f: HealthFeature; scale: number }) {
  return (
    <li className="drift-row">
      <div className="drift-name">
        <strong>{f.label}</strong>
        <Chip tone={DRIFT_TONES[f.state]}>{DRIFT_WORDS[f.state]}</Chip>
      </div>
      <div className="drift-track" aria-hidden="true">
        <span className={`drift-bar drift-${f.state}`} style={{ width: at(f.psi, scale) }} />
        <span className="drift-line" style={{ left: at(PSI_WATCH, scale) }} />
        <span className="drift-line drift-line-strong" style={{ left: at(PSI_DRIFTED, scale) }} />
        <span className="drift-tick" style={{ left: at(f.nullPsi, scale) }} />
      </div>
      <p className="drift-numbers muted">
        PSI <Score value={f.psi} pin={f.pin} label={`PSI of ${f.label}`} />, noise gives up to {f.nullPsi.toFixed(3)}
        {f.ks !== undefined && f.nullKs !== undefined && <>; KS {f.ks.toFixed(3)}, noise up to {f.nullKs.toFixed(3)}</>}
        ; missing {share(f.missingRef)} then {share(f.missingNow)}
        {f.importance !== undefined && <>; weight in the model {share(f.importance)}</>}
      </p>
    </li>
  );
}

function DriftPanel({ h }: { h: ModelHealth }) {
  const scale = scaleOf(h.features);
  return (
    <Card title="Data drift per feature">
      <p className="muted">PSI of each feature on today&apos;s scoring records against the reference scoring records of the training data. The thin line is 0.1 (watch), the thick line 0.2 (drifted); these are a common rule of thumb, not values CEAP measured. The tick is what noise alone gives for {h.records ? count(h.records.value) : 'this many'} records. A feature is flagged only above both.{h.weightsVersion ? ` Each weight in the model is that of version ${h.weightsVersion}.` : ''}</p>
      <ol className="drift-list" aria-label="Features, most drifted first">{h.features.map((f) => <DriftRow key={f.feature} f={f} scale={scale} />)}</ol>
      <div className="visually-hidden">
        <table>
          <caption>PSI per feature</caption>
          <thead><tr><th scope="col">Feature</th><th scope="col">PSI</th><th scope="col">Noise limit</th><th scope="col">State</th></tr></thead>
          <tbody>{h.features.map((f) => <tr key={f.feature}><th scope="row">{f.label}</th><td>{f.psi}</td><td>{f.nullPsi}</td><td>{f.state}</td></tr>)}</tbody>
        </table>
      </div>
    </Card>
  );
}

function PredictionPanel({ f }: { f: HealthFeature }) {
  if (f.bins.length <= 2) {
    return <Card title="Prediction drift"><p>Too few distinct chances to judge: the reference chances fall in {f.bins.length} bins, so a PSI says nothing.</p></Card>;
  }
  return (
    <Card title="Prediction drift">
      <p className="muted">The model&apos;s chances on today&apos;s records against the reference records, in the bins of the reference. PSI <Score value={f.psi} pin={f.pin} label="PSI of the chances" />, noise gives up to {f.nullPsi.toFixed(3)}: {DRIFT_WORDS[f.state].toLowerCase()}.</p>
      <ul className="bin-list">
        {f.bins.map((b, i) => (
          <li key={b} className="bin-row">
            <span className="bin-label">{b}</span>
            <span className="bin-pair" role="img" aria-label={`${b}: reference ${share(f.refShares[i])}, today ${share(f.nowShares[i])}`}>
              <span className="bin-bar bin-ref" style={{ width: share(f.refShares[i]) }} />
              <span className="bin-bar bin-now" style={{ width: share(f.nowShares[i]) }} />
            </span>
          </li>
        ))}
      </ul>
      <p className="muted"><span className="bin-key bin-ref" /> reference <span className="bin-key bin-now" /> today</p>
    </Card>
  );
}

function SkewPanel({ h }: { h: ModelHealth }) {
  return (
    <Card title="Training-serving skew (known at training)">
      {h.skew.length === 0 ? <p>No feature differs between the train split and the reference scoring records.</p> : (
        <>
          <p className="muted">Measured once, when this version trained: the labelled train split against the open records it then scored. It is skew, not drift.</p>
          <ul className="plain-list">{h.skew.map((s) => <li key={s.feature}><strong>{s.label}</strong>: PSI {s.psi.toFixed(2)}, missing {share(s.missingTrain)} in training and {share(s.missingScoring)} when scoring</li>)}</ul>
        </>
      )}
    </Card>
  );
}

function waitNote(h: ModelHealth): string {
  const l = h.labels;
  if (!l) return '';
  const horizon = l.horizonDays ? `; the horizon is ${l.horizonDays} days` : '';
  return horizon + (h.records && l.waiting < h.records.value ? '; the rest already have one' : '');
}

function earlierConcept(h: ModelHealth): string {
  const earlier = h.concept?.state === 'not_measured' && h.series.some((s) => s.reason.includes('concept drift'));
  return earlier ? ' Concept drift in the timeline below was measured on earlier data versions.' : '';
}

function LabelsPanel({ h }: { h: ModelHealth }) {
  const l = h.labels;
  if (!l) return null;
  return (
    <Card title="Labels">
      <ul className="plain-list">
        <li>Newest label: {l.newestLabel ? dateTime(l.newestLabel) : 'none yet'}</li>
        {l.note ? <li>{l.note}</li> : <li><PinnedValue value={l.waiting} unit="count" pin={l.pin ?? ''} label="predictions that wait for a label" /> predictions of the newest 60 days still wait for a label{waitNote(h)}.</li>}
        {l.late && <li>No new label within the horizon.</li>}
        {h.concept && <li>{h.concept.text} {h.concept.pin && <SourceButton pin={h.concept.pin} label="Source" />}{earlierConcept(h)}</li>}
      </ul>
    </Card>
  );
}

function gainText(v?: number): string {
  if (v === undefined) return 'not measured';
  return `${v >= 0 ? '+' : ''}${(100 * v).toFixed(1)}%`;
}

function PointRow({ p }: { p: ShadowPoint }) {
  const pos = (v: number) => `${Math.max(0, Math.min(100, (v - 0.4) / 0.6 * 100))}%`;
  const span = (lo: number, hi: number) => ({ left: pos(lo), width: `calc(${pos(hi)} - ${pos(lo)})` });
  return (
    <tr>
      <th scope="row">Data version {p.dataVersion}</th>
      <td>{count(p.records)} records, {count(p.positives)} positive</td>
      <td>{p.championVersion ? `version ${p.championVersion}` : 'the rule (band rates)'}: AUC {p.championAuc.toFixed(3)} ({p.championLow.toFixed(3)} to {p.championHigh.toFixed(3)})</td>
      <td>version {p.challengerVersion}: AUC <Score value={p.challengerAuc} pin={p.pin} label="challenger AUC" /> ({p.challengerLow.toFixed(3)} to {p.challengerHigh.toFixed(3)})</td>
      <td>{gainText(p.challengerGain)}</td>
      <td>{p.challengerCalibration === undefined ? 'not measured' : `${p.challengerCalibration.toFixed(3)} (what decides ${p.championCalibration?.toFixed(3) ?? 'not measured'})`}</td>
      <td className="ci-cell" aria-hidden="true">
        <span className="ci ci-champion" style={span(p.championLow, p.championHigh)} />
        <span className="ci ci-challenger" style={span(p.challengerLow, p.challengerHigh)} />
      </td>
    </tr>
  );
}

function ShadowPanel({ h }: { h: ModelHealth }) {
  return (
    <Card title="Champion vs challenger">
      {h.challenger === undefined ? <p>No challenger: no earlier champion and no other version that passed the label checks has a saved model.</p> : (
        <p className="muted">Version {h.challenger}{h.challengerRole ? `, ${h.challengerRole},` : ''} scores each new data version next to what decides now. No action reads its scores. When labels arrive, CEAP compares the two on the same records, with 95% intervals. It compares them only with each other: open records differ from the reviewed records of the test set.</p>
      )}
      {h.points.length === 0 ? <p>No labels have arrived yet for shadow-scored records.</p> : (
        <table className="stack">
          <thead><tr><th scope="col">Scored on</th><th scope="col">Labels</th><th scope="col">What decides</th><th scope="col">Challenger</th><th scope="col">Top-10% gain of the challenger</th><th scope="col">Calibration error of the challenger</th><th scope="col"><span className="visually-hidden">Intervals</span></th></tr></thead>
          <tbody>{h.points.map((p) => <PointRow key={p.dataVersion} p={p} />)}</tbody>
        </table>
      )}
      {h.barText && <p>{h.barText}</p>}
      {h.gateText && <p className="muted" id="gate">{h.gateText}</p>}
    </Card>
  );
}

function Series({ h }: { h: ModelHealth }) {
  if (h.series.length < 2) return null;
  return (
    <Card title="Health over data versions">
      <ol className="series-list">
        {h.series.map((s) => <li key={s.dataVersion}><Chip tone={HEALTH_TONES[s.state]}>{HEALTH_WORDS[s.state]}</Chip> Data version {s.dataVersion}{s.replay ? ` (${replayWords(s.replay)})` : ''}: {plainHealth(s.reason)}{s.note && <span className="muted"> {s.note}</span>}</li>)}
      </ol>
      <p className="muted">Concept drift is a change in how the features relate to the label; CEAP measures it only on new labels (<a href={sourceUrl('docs/13-how-ceap-learns.md#model-health-milestone-40b')} target="_blank" rel="noreferrer">How CEAP learns</a>).</p>
    </Card>
  );
}

function Body({ h }: { h: ModelHealth }) {
  if (!h.dataVersion) return h.attention ? null : <p>{plainHealth(h.verdict)}</p>;
  return (
    <>
      {h.tooFew ? <Banner tone="info" icon="info">{h.verdict}</Banner> : <div id="drift"><DriftPanel h={h} /></div>}
      {h.prediction && <PredictionPanel f={h.prediction} />}
      <SkewPanel h={h} />
      <LabelsPanel h={h} />
      <div id="shadow"><ShadowPanel h={h} /></div>
      <Series h={h} />
    </>
  );
}

function Reference({ h }: { h: ModelHealth }) {
  if (!h.referenceDataVersion) return null;
  const replay = h.referenceReplay ? ` (${replayWords(h.referenceReplay)})` : '';
  const built = h.referenceBuiltAt ? ` on ${dateTime(h.referenceBuiltAt)}` : '';
  return (
    <>
      <p className="muted">Compared with the reference of model version {h.modelVersion}, built on data version {h.referenceDataVersion}{replay}{built}.</p>
      {h.measured && <p className="measured-note">{h.measured}</p>}
    </>
  );
}

function BackLinks({ family }: { family?: string }) {
  if (!family) return <p><Link to="/models">Back to Models</Link></p>;
  return <p><Link to={`/data/${family}/brain`}>Back to What CEAP learned</Link> · <Link to="/models">All models</Link></p>;
}

function Notes({ h }: { h: ModelHealth }) {
  return (
    <>
      {h.replay && <Banner tone="info" icon="info">Data version {h.dataVersion}: {replayWords(h.replay)}. The labels are real; only the arrival of versions is replayed.</Banner>}
      {h.skipped && <Banner tone="info" icon="info">{plainHealth(h.skipped)} This is a cost cap: the monitor runs at most 2 times a day per dataset and up to USD 5.00 a month. The next data version starts the next run.</Banner>}
      {h.attention && h.dataVersion && <Banner tone="warning" icon="info">{plainHealth(h.attention)}</Banner>}
      {h.next && !h.attention && <p className="next-step"><strong>Next:</strong> {plainHealth(h.next)} <Link to={`/models/${h.ref}/remedy`} className="text-link">Remedies</Link></p>}
    </>
  );
}

export function ModelHealthPage() {
  const { name = '' } = useParams();
  const health = useModelHealth(name);
  if (health.isPending) return <Skeleton label="Reading the model health" />;
  if (health.isError) return <ErrorState error={health.error} onRetry={() => void health.refetch()} />;
  const h = health.data;
  return (
    <div className="page health-page">
      <PageHeader title={`Model health: ${readableName(h.name)}`} subtitle={`Learned on ${h.family ? familyName(h.family) : 'a program'}`}>
        <p className="verdict health-verdict"><Chip tone={HEALTH_TONES[h.state]}>{HEALTH_WORDS[h.state]}</Chip> {plainHealth(h.verdict)}</p>
      </PageHeader>
      <OwnerLine kind="model" id={h.ref} />
      <Notes h={h} />
      <section aria-label="Model health steps" className="loop">
        <ol className="step-grid step-grid-five">{h.steps.map((c) => <StepView key={c.number} card={c} />)}</ol>
      </section>
      <Reference h={h} />
      <Body h={h} />
      <p><Link to={`/models/${h.ref}/gaps`}>Where the error comes from</Link> · <Link to={`/models/${h.ref}/remedy`}>Remedies</Link></p>
      <BackLinks family={h.family} />
    </div>
  );
}
