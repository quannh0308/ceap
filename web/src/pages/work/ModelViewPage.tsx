import { lazy, Suspense, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import type { components } from '../../api/schema';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { count, dateTime, duration, money, percent } from '../../lib/format';
import { familyName, readableName } from '../../lib/words';
import { Chip, type Tone } from '../../ui/Chip';
import { useChartColors } from '../../ui/chartTheme';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { HEALTH_WORDS } from './docQueries';
import { buildForecastOption, buildGainsOption, buildPrecisionOption, buildRocOption, type CurvePoint, type ForecastPoint } from './modelCharts';
import { ClipFrames, type Clip } from '../../components/charts/ClipFrames';
import { Confusion, type ConfusionData } from '../../components/charts/Confusion';
import { Saliency, type Shot } from '../../components/charts/Saliency';

import './modelView.css';

const Chart = lazy(() => import('../../ui/Chart'));

type ViewChart = NonNullable<components['schemas']['ModelView']['chart']> & { confusion?: ConfusionData; images?: Shot[]; clips?: Clip[] };
export type ModelView = components['schemas']['ModelView'] & { chart?: ViewChart; charts?: ViewChart[] };
type Verdict = NonNullable<ModelView['verdict']>;
type Version = components['schemas']['ModelViewVersion'];
type Group = components['schemas']['ModelExampleGroup'];

export function useModelView(name: string) {
  const api = useApi();
  return useQuery({ queryKey: ['model-view', name], queryFn: async () => readData(await api.GET('/models/{name}/view', { params: { path: { name } } })), staleTime: 60_000 });
}

export const VERDICT_WORDS: Record<string, string> = { beats: 'Beats its baseline', even: 'Not clearly better', loses: 'Loses to its baseline', no_baseline: 'No baseline', not_trained: 'Not trained yet' };
export const VERDICT_TONES: Record<string, Tone> = { beats: 'success', even: 'warning', loses: 'error', no_baseline: 'neutral', not_trained: 'neutral' };
const KIND_WORDS: Record<string, string> = { classifier: 'Predicts a yes or no', forecast: 'Forecast', segments: 'Groups', ranker: 'Ranks for a program' };
const HEALTH_TONES: Record<string, Tone> = { attention: 'error', watch: 'warning', healthy: 'success', not_monitored: 'neutral' };

export function kindWords(kind?: string): string {
  return kind ? (KIND_WORDS[kind] ?? kind) : 'Model';
}

/** scoreOf is how a verdict's measure reads: pairs of 100 for an AUC, a percentage otherwise. */
function scoreOf(v: Verdict, value: number): string {
  if (/pairs/.test(v.measure ?? '')) return `${Math.round(value * 100)} of 100`;
  return percent(value);
}

function VerdictBars({ v }: { v: Verdict }) {
  if (v.model == null || v.baseline == null) return null;
  const top = Math.max(v.model, v.baseline, 1e-9);
  const rows = [{ label: 'The model', value: v.model, cls: 'result-fill-0' }, { label: v.baselineName ?? 'The baseline', value: v.baseline, cls: 'result-fill-1' }];
  return (
    <figure className="result-bars" aria-label={`${v.measure}: the model ${scoreOf(v, v.model)}, ${v.baselineName} ${scoreOf(v, v.baseline)}`}>
      {rows.map((r) => (
        <div key={r.label} className="result-row">
          <span className="result-label">{r.label}</span>
          <span className="result-track" aria-hidden="true"><span className={`result-fill ${r.cls}`} style={{ width: `${(100 * r.value) / top}%` }} /></span>
          <span className="result-value">{scoreOf(v, r.value)}</span>
        </div>
      ))}
      <figcaption className="muted">{v.measure}{v.higherIsBetter === false ? ', lower is better' : ''}{v.low != null && v.high != null ? `. The gain over the baseline is between ${v.low.toFixed(3)} and ${v.high.toFixed(3)} (95% range).` : ''}</figcaption>
    </figure>
  );
}

function VerdictCard({ v }: { v: ModelView }) {
  const verdict = v.verdict;
  return (
    <Card title="How good it is">
      {verdict?.state ? <p><Chip tone={VERDICT_TONES[verdict.state]}>{VERDICT_WORDS[verdict.state]}</Chip></p> : <p className="muted">No verdict recorded.</p>}
      {verdict?.text && <p className="verdict">{verdict.text}</p>}
      {verdict && <VerdictBars v={verdict} />}
    </Card>
  );
}

function Legend({ items }: { items: { label: string; cls: string }[] }) {
  return <ul className="chart-legend">{items.map((i) => <li key={i.label}><span className={`legend-swatch ${i.cls}`} aria-hidden="true" />{i.label}</li>)}</ul>;
}

function CurveTable({ caption, curve, baseline }: { caption: string; curve: CurvePoint[]; baseline: string }) {
  return (
    <div className="visually-hidden">
      <table>
        <caption>{caption}</caption>
        <thead><tr><th scope="col">Rows picked</th><th scope="col">Outcomes the model finds</th><th scope="col">Outcomes {baseline} finds</th><th scope="col">Picked rows right, model</th></tr></thead>
        <tbody>{curve.map((p) => <tr key={p.share}><th scope="row">{percent(p.share ?? 0)}</th><td>{percent(p.recall ?? 0)}</td><td>{percent(p.ruleRecall ?? 0)}</td><td>{percent(p.precision ?? 0)}</td></tr>)}</tbody>
      </table>
    </div>
  );
}

/** gainsAt says the share of the outcome the model and its baseline find in the top 10% of rows. */
function gainsAt(curve: CurvePoint[], baseline: string): string {
  const p = curve.find((c) => c.share === 0.1);
  if (!p) return '';
  return `In the 10% of rows it ranks highest, the model finds ${percent(p.recall ?? 0)} of the outcomes; ${baseline} finds ${percent(p.ruleRecall ?? 0)}; picking at random finds 10%.`;
}

function GainsCharts({ curve, baseline }: { curve: CurvePoint[]; baseline: string }) {
  const colors = useChartColors();
  const legend = <Legend items={[{ label: 'The model', cls: 'swatch-accent' }, { label: baseline, cls: 'swatch-muted' }, { label: 'Picking at random', cls: 'swatch-line' }]} />;
  return (
    <>
      <p>{gainsAt(curve, baseline)}</p>
      {legend}
      <div className="model-charts">
        <figure><figcaption><strong>Gains</strong> <span className="muted">outcomes found as more rows are picked</span></figcaption>
          <Chart option={buildGainsOption(curve, colors, baseline)} label="Gains: share of outcomes found against share of rows picked" height={200} /></figure>
        <figure><figcaption><strong>ROC</strong> <span className="muted">outcomes found against false alarms</span></figcaption>
          <Chart option={buildRocOption(curve, colors, baseline)} label="ROC: share of outcomes found against share of false alarms" height={200} /></figure>
        <figure><figcaption><strong>Precision</strong> <span className="muted">how often a picked row is right</span></figcaption>
          <Chart option={buildPrecisionOption(curve, colors, baseline)} label="Precision: share of picked rows that hold the outcome against share of outcomes found" height={200} /></figure>
      </div>
      <CurveTable caption="Gains, ROC and precision at each share of rows picked" curve={curve} baseline={baseline} />
    </>
  );
}

function ForecastChart({ points, baseline }: { points: ForecastPoint[]; baseline: string }) {
  const colors = useChartColors();
  return (
    <>
      <Legend items={[{ label: 'What happened', cls: 'swatch-strong' }, { label: 'The forecast, with its range', cls: 'swatch-accent' }, { label: baseline, cls: 'swatch-muted' }]} />
      <Chart option={buildForecastOption(points, colors, baseline)} label="Forecast against what happened in the backtest, with the forecast's range and the baseline" height={240} />
      <div className="visually-hidden">
        <table>
          <caption>Backtest totals per step</caption>
          <thead><tr><th scope="col">Step</th><th scope="col">What happened</th><th scope="col">Forecast</th><th scope="col">Baseline</th></tr></thead>
          <tbody>{points.map((p) => <tr key={p.step}><th scope="row">{p.step}</th><td>{count(p.actual ?? 0)}</td><td>{count(p.forecast ?? 0)}</td><td>{count(p.baseline ?? 0)}</td></tr>)}</tbody>
        </table>
      </div>
    </>
  );
}

function Segments({ c, v }: { c: ViewChart; v: ModelView }) {
  const segs = c.segments ?? [];
  return (
    <ul className="model-segments">
      {segs.map((s) => (
        <li key={s.name}>
          <span className="result-label">{s.name}</span>
          <span className="result-track" aria-hidden="true"><span className="result-fill result-fill-0" style={{ width: `${100 * (s.share ?? 0)}%` }} /></span>
          <span>{percent(s.share ?? 0)} ({count(s.rows ?? 0)} {v.forWhom})</span>
          {s.profile && <span className="muted">: {s.profile}</span>}
        </li>
      ))}
    </ul>
  );
}

const gains = (c: ViewChart, baseline: string) => (c.curve?.length ? <GainsCharts curve={c.curve} baseline={baseline} /> : null);

const CHARTS: Record<string, (c: ViewChart, v: ModelView, baseline: string) => JSX.Element | null> = {
  gains: (c, _v, baseline) => gains(c, baseline),
  roc_gains: (c, _v, baseline) => gains(c, baseline),
  forecast: (c, _v, baseline) => (c.forecast?.length ? <><p className="muted">{c.measure}</p><ForecastChart points={c.forecast} baseline={baseline} /></> : null),
  segments: (c, v) => (c.segments?.length ? <Segments c={c} v={v} /> : null),
  confusion: (c) => (c.confusion ? <Confusion data={c.confusion} /> : null),
  saliency: (c) => (c.images?.length ? <Saliency shots={c.images} /> : null),
  clip_frames: (c) => (c.clips?.length ? <ClipFrames clips={c.clips} /> : null),
};

export const CHART_NOT_RECORDED = 'Not recorded: this chart has no recorded points behind it, so CEAP draws none.';

function ChartBody({ c, v }: { c: ViewChart; v: ModelView }) {
  const draw = CHARTS[c.kind ?? ''];
  const body = draw ? draw(c, v, v.verdict?.baselineName ?? 'the baseline') : null;
  if (!body) return <p className="muted">{CHART_NOT_RECORDED}</p>;
  return <>{body}{c.source && <p className="muted">Drawn from {c.source}.</p>}</>;
}

function ChartCard({ v }: { v: ModelView }) {
  const charts = [v.chart, ...(v.charts ?? [])].filter((c): c is ViewChart => !!c);
  if (charts.length === 0) return null;
  return (
    <Card title="The chart for this kind of model">
      {charts.map((c, i) => (
        <div key={`${c.kind ?? 'chart'}-${i}`} className="model-chart">
          <Suspense fallback={<Skeleton label="Drawing the chart" />}><ChartBody c={c} v={v} /></Suspense>
        </div>
      ))}
    </Card>
  );
}

function Drivers({ v }: { v: ModelView }) {
  const drivers = v.drivers ?? [];
  if (drivers.length === 0) return null;
  const top = Math.max(...drivers.map((d) => d.weight), 1e-9);
  const arrow: Record<string, string> = { up: 'more of it, more likely', down: 'more of it, less likely', mixed: 'depends on the value' };
  return (
    <Card title="What drives it">
      <ul className="model-drivers">
        {drivers.map((d) => (
          <li key={d.feature}>
            <span className="result-label">{d.label}</span>
            <span className="result-track" aria-hidden="true"><span className="result-fill result-fill-0" style={{ width: `${(100 * d.weight) / top}%` }} /></span>
            <span>{percent(d.weight)} of the model's weight{d.direction ? `, ${arrow[d.direction]}` : ''}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function GroupRows({ groups }: { groups: Group[] }) {
  return <>{groups.map((g) => <tr key={g.label}><th scope="row">{g.label}</th><td>{count(g.rows ?? 0)}</td><td>{g.chance != null ? percent(g.chance) : '—'}</td><td>{g.observed != null ? percent(g.observed) : '—'}</td></tr>)}</>;
}

function Examples({ v }: { v: ModelView }) {
  const e = v.examples;
  if (!e) return null;
  return (
    <Card title="Examples">
      <p className="muted">{e.note}</p>
      <table className="stack">
        <thead><tr><th scope="col">Group</th><th scope="col">{e.unit ?? 'Rows'}</th><th scope="col">Chance it gave</th><th scope="col">Had the outcome</th></tr></thead>
        <tbody><GroupRows groups={e.top ?? []} /><GroupRows groups={e.bottom ?? []} /></tbody>
      </table>
    </Card>
  );
}

const STATE_WORDS: Record<string, string> = { promoted: 'Promoted', refused: 'Refused', failed: 'Failed its checks', retired: 'Retired', candidate: 'Candidate' };
const STATE_TONES: Record<string, Tone> = { promoted: 'success', refused: 'warning', failed: 'error', retired: 'neutral', candidate: 'neutral' };

function versionScore(v: Version, verdict?: Verdict): string {
  if (v.model == null) return '—';
  const fake = { measure: verdict?.measure } as Verdict;
  return `${scoreOf(fake, v.model)}${v.baseline != null ? ` (baseline ${scoreOf(fake, v.baseline)})` : ''}`;
}

const orDash = (v?: string) => v ?? '—';

function CompareTable({ left, right, verdict }: { left: Version; right: Version; verdict?: Verdict }) {
  const rows: [string, (x: Version) => string][] = [
    ['Result', (x) => orDash(STATE_WORDS[x.state ?? ''])],
    ['Score', (x) => versionScore(x, verdict)],
    ['Trained', (x) => (x.trainedAt ? dateTime(x.trainedAt) : '—')],
    ['Why', (x) => orDash(x.reason)],
  ];
  return (
    <table className="stack">
      <thead><tr><th scope="col"><span className="visually-hidden">What</span></th><th scope="col">Version {left.version}</th><th scope="col">Version {right.version}</th></tr></thead>
      <tbody>{rows.map(([label, read]) => <tr key={label}><th scope="row">{label}</th><td>{read(left)}</td><td>{read(right)}</td></tr>)}</tbody>
    </table>
  );
}

function Compare({ versions, verdict }: { versions: Version[]; verdict?: Verdict }) {
  const [a, setA] = useState(versions[1]?.version ?? 0);
  const [b, setB] = useState(versions[0]?.version ?? 0);
  const left = versions.find((v) => v.version === a);
  const right = versions.find((v) => v.version === b);
  const options = versions.map((v) => <option key={v.version} value={v.version}>Version {v.version}</option>);
  return (
    <div className="compare">
      <p className="compare-picks">
        <label>Compare <select value={a} onChange={(e) => setA(Number(e.target.value))}>{options}</select></label>{' '}
        <label>with <select value={b} onChange={(e) => setB(Number(e.target.value))}>{options}</select></label>
      </p>
      {left && right && <CompareTable left={left} right={right} verdict={verdict} />}
    </div>
  );
}

function Versions({ v }: { v: ModelView }) {
  const versions = v.versions ?? [];
  if (versions.length === 0) return null;
  return (
    <Card title="Versions">
      <ol className="model-versions">
        {versions.map((x) => (
          <li key={x.version}>
            <strong>Version {x.version}</strong>{x.live && <> <Chip tone="primary">Live</Chip></>} <Chip tone={STATE_TONES[x.state ?? ''] ?? 'neutral'}>{STATE_WORDS[x.state ?? ''] ?? x.state}</Chip>
            <span className="muted"> {x.trainedAt ? dateTime(x.trainedAt) : ''} · {versionScore(x, v.verdict)}</span>
            {x.reason && <p>{x.reason}</p>}
          </li>
        ))}
      </ol>
      {versions.length > 1 && <Compare versions={versions} verdict={v.verdict} />}
    </Card>
  );
}

function Run({ label, run }: { label: string; run?: components['schemas']['ModelViewRun'] }) {
  if (!run) return null;
  const parts = [run.at && dateTime(run.at), run.state, run.seconds != null && `took ${duration(run.seconds)}`, run.costUsd != null && `cost ${money(run.costUsd)}`].filter(Boolean);
  return <li><strong>{label}:</strong> {parts.join(' · ')}{run.link && <> · <Link to={run.link}>open</Link></>}</li>;
}

function Health({ v }: { v: ModelView }) {
  const h = v.health;
  if (!h) return null;
  return (
    <Card title="Health">
      <p><Chip tone={HEALTH_TONES[h.state ?? ''] ?? 'neutral'}>{HEALTH_WORDS[h.state ?? ''] ?? h.state}</Chip> {h.reason}</p>
      <ul className="plain-list"><Run label="Last training" run={h.lastTrain} /><Run label="Last scoring" run={h.lastScore} /></ul>
      {h.link && <p><Link to={h.link}>Drift and accuracy over time</Link></p>}
    </Card>
  );
}

function Lineage({ v }: { v: ModelView }) {
  const l = v.lineage;
  if (!l) return null;
  return (
    <Card title="Where it came from">
      {l.tables && l.tables.length > 0 && <><p>It learnt from:</p><ul className="plain-list">{l.tables.map((t) => <li key={`${t.dataset}${t.version}`}>{t.dataset}{t.version ? `, version ${t.version}` : ''}</li>)}</ul></>}
      {l.split && <p><strong>Split:</strong> {l.split}</p>}
      {l.job && <p><strong>Made by:</strong> {l.job}</p>}
      {l.code && <p><strong>Code:</strong> {l.code}</p>}
    </Card>
  );
}

function UsedBy({ v }: { v: ModelView }) {
  const uses = v.usedBy ?? [];
  return (
    <Card title="Where it is used">
      {v.decision && <p>{v.decision}</p>}
      {uses.length === 0 ? <p className="muted">Nothing uses it yet.</p> : (
        <ul className="plain-list">{uses.map((u) => <li key={`${u.kind}${u.title}`}>{u.link ? <Link to={u.link}>{u.title}</Link> : u.title} {u.state && <span className="muted">({u.state})</span>}</li>)}</ul>
      )}
    </Card>
  );
}

function Absent({ v }: { v: ModelView }) {
  const blocks = v.absent ?? [];
  if (blocks.length === 0) return null;
  const words: Record<string, string> = { verdict: 'Verdict', chart: 'Chart', drivers: 'What drives it', examples: 'Examples', versions: 'Versions', lineage: 'Where it came from' };
  return (
    <Card title="Not recorded for this model">
      <ul className="plain-list">{blocks.map((b) => <li key={b.block}><strong>{words[b.block ?? ''] ?? b.block}:</strong> {b.reason}</li>)}</ul>
    </Card>
  );
}

function subtitleOf(v: ModelView): string {
  const where = [kindWords(v.kind), v.forWhom && `for each of the ${v.forWhom}`, v.family && familyName(v.family)].filter(Boolean).join(' · ');
  return [v.predicts, where].filter(Boolean).join(' · ');
}

function PageChecks({ checks }: { checks?: string[] }) {
  if (!checks || checks.length === 0) return null;
  return <Banner tone="warning" icon="error">CEAP's own check of this page: {checks.join(' ')}</Banner>;
}

function ModelViewBody({ v }: { v: ModelView }) {
  return (
    <div className="page model-view">
      <PageHeader title={readableName(v.title ?? v.ref)} subtitle={subtitleOf(v)} />
      <p><Link to="/models">All models</Link>{v.family && <> · <Link to={`/data/${v.family}/brain`}>What CEAP learned on {familyName(v.family)}</Link></>}</p>
      <PageChecks checks={v.checks} />
      <div className="model-view-grid"><VerdictCard v={v} /><UsedBy v={v} /></div>
      <ChartCard v={v} />
      <div className="model-view-grid"><Drivers v={v} /><Examples v={v} /></div>
      <Versions v={v} />
      <div className="model-view-grid"><Health v={v} /><Lineage v={v} /></div>
      <Absent v={v} />
    </div>
  );
}

export function ModelViewPage() {
  const { name = '' } = useParams();
  const view = useModelView(name);
  if (view.isPending) return <div className="page"><Skeleton label="Reading the model" /></div>;
  if (view.isError) return <div className="page"><ErrorState error={view.error} onRetry={() => void view.refetch()} /></div>;
  return <ModelViewBody v={view.data} />;
}
