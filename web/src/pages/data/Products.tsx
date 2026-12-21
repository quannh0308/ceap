import { SourceButton } from '../work/SourcePanel';
import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { count, percent } from '../../lib/format';
import { labelCategory } from './categories';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem, PageHeader, Skeleton } from '../../ui/Surfaces';
import { FIRST_PAGE, useActions, useProducts, useStartAction, type DatasetProducts, type ProductQuery, type ProductRow } from './homeQueries';
import { FILTERS, FLAGS, SORTS } from './homeWords';
import { describeState, NotReady } from './NotReady';
import { describeRisk, hintRisk } from './brainWords';

const WATCH_ACTION = 'watch-late-orders';

const DOLLARS = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 });
const CENTS = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 2 });

function dollars(n: number): string {
  return DOLLARS.format(n);
}

export function unitPrice(n: number): string {
  return n < 10 ? CENTS.format(n) : DOLLARS.format(n);
}

export interface ShopFit {
  reviews: boolean;
  catalog: boolean;
}

const REVIEW_FILTERS = ['no_review', 'low_score'];
const CATALOG_FILTERS = ['few_photos', 'incomplete'];
const REVIEW_SORTS = ['reviews', 'score', 'no_review'];
const CATALOG_SORTS = ['completeness'];

function counted(data: DatasetProducts, names: string[]): boolean {
  return data.filters.some((f) => names.includes(f.filter) && f.count > 0);
}

export function fitShop(data: DatasetProducts): ShopFit {
  return {
    reviews: counted(data, REVIEW_FILTERS) || data.rows.some((r) => r.reviews > 0 || r.score !== undefined),
    catalog: counted(data, CATALOG_FILTERS) || data.rows.some((r) => r.photos !== undefined || r.category !== undefined),
  };
}

function fitsFilter(fit: ShopFit, filter: string): boolean {
  return (fit.reviews || !REVIEW_FILTERS.includes(filter)) && (fit.catalog || !CATALOG_FILTERS.includes(filter));
}

function fitsSort(fit: ShopFit, sort: string): boolean {
  return (fit.reviews || !REVIEW_SORTS.includes(sort)) && (fit.catalog || !CATALOG_SORTS.includes(sort));
}

export function shortProduct(id: string): string {
  return id.length > 12 ? `\u2026${id.slice(-6)}` : id;
}

export function describeProduct(row: ProductRow): string {
  const parts: string[] = [];
  if (row.revenue !== undefined && row.units > 0) parts.push(`${unitPrice(row.revenue / row.units)} each`);
  if (row.photos !== undefined) parts.push(`${count(row.photos)} ${row.photos === 1 ? 'photo' : 'photos'}`);
  parts.push(shortProduct(row.product));
  return parts.join(' \u00b7 ');
}

export function pickCampaign(rows: ProductRow[]): string {
  const ids = rows.map((r) => r.next?.actionId).filter((a): a is string => a?.startsWith('campaign-') ?? false);
  const tally = new Map<string, number>();
  ids.forEach((a) => tally.set(a, (tally.get(a) ?? 0) + 1));
  return [...tally].sort((a, b) => b[1] - a[1])[0]?.[0] ?? 'campaign-reviews';
}

function FilterChips({ data, fit, query, onChange }: { data: DatasetProducts; fit: ShopFit; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  return (
    <div className="chip-row" aria-label="Filters">
      {data.filters.filter((f) => fitsFilter(fit, f.filter)).map((f) => (
        <Chip key={f.filter} selected={query.filter === f.filter} onClick={() => onChange({ ...query, filter: f.filter, offset: 0 })}>
          {FILTERS[f.filter] ?? f.filter} ({count(f.count)})
        </Chip>
      ))}
      <SourceButton pin={data.pins?.[query.filter]} label="Source of this count" />
      <SourceButton pin={data.pins?.rows} label="Source of the rows" />
    </div>
  );
}

function Toolbar({ fit, query, onChange }: { fit: ShopFit; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  const [text, setText] = useState(query.q);
  return (
    <form className="product-toolbar" role="search" onSubmit={(e) => { e.preventDefault(); onChange({ ...query, q: text.trim(), offset: 0 }); }}>
      <label className="field"><span>Search</span><input type="search" value={text} placeholder={fit.catalog ? 'Product or category' : 'Product'} onChange={(e) => setText(e.target.value)} /></label>
      <label className="field"><span>Sort by</span>
        <select value={query.sort} onChange={(e) => onChange({ ...query, sort: e.target.value, offset: 0 })}>
          {Object.entries(SORTS).filter(([value]) => fitsSort(fit, value)).map(([value, text]) => <option key={value} value={value}>{text}</option>)}
        </select>
      </label>
    </form>
  );
}

function RiskCell({ risk, hint }: { risk?: number; hint: string }) {
  if (risk === undefined) return <td data-label="Bad review risk">{'\u2013'}</td>;
  const r = describeRisk(risk);
  return <td data-label="Bad review risk"><Chip tone={r.tone} title={`${r.label}. ${hint}`}>{percent(risk)}</Chip></td>;
}

export function nameProduct(row: ProductRow, fit: ShopFit): string {
  if (row.name) return sentenceCase(row.name);
  return labelCategory(row.category) || (fit.catalog ? 'No category' : `Item ${row.product}`);
}

export function sentenceCase(text: string): string {
  if (text !== text.toUpperCase()) return text;
  const lower = text.toLowerCase();
  return lower.charAt(0).toUpperCase() + lower.slice(1);
}

function describeLine(row: ProductRow, fit: ShopFit): string {
  if (fit.catalog || row.revenue === undefined || row.units <= 0) return describeProduct(row);
  const price = `${unitPrice(row.revenue / row.units)} each`;
  return row.name ? `${price} \u00b7 ${row.product}` : price;
}

/** hasGaps is whether any listed product has a gap or a next action; a shop with none, such as order lines with no
 * reviews and no catalog, shows neither column and nothing to select. */
export function hasGaps(rows: ProductRow[]): boolean {
  return rows.some((r) => r.flags.length > 0 || r.next !== undefined);
}

function ProductLine({ row, fit, gaps, selected, onToggle, risk }: { row: ProductRow; fit: ShopFit; gaps: boolean; selected: boolean; onToggle: () => void; risk?: string }) {
  return (
    <tr className={selected ? 'selected' : undefined}>
      {gaps && <td><input type="checkbox" aria-label={`Select ${fit.catalog ? `${labelCategory(row.category)} ${shortProduct(row.product)}` : nameProduct(row, fit)}`.trim()} checked={selected} onChange={onToggle} /></td>}
      <th scope="row" data-label="Product"><span className="product-category">{nameProduct(row, fit)}</span><span className="product-detail muted" title={row.product}>{describeLine(row, fit)}</span></th>
      <td data-label="Sold" className="num">{count(row.units)}</td>
      <td data-label="Revenue" className="num">{row.revenue === undefined ? '\u2013' : dollars(row.revenue)}</td>
      <FitCells row={row} fit={fit} />
      {risk && <RiskCell risk={row.risk} hint={risk} />}
      {gaps && <GapCells row={row} />}
    </tr>
  );
}

function FitCells({ row, fit }: { row: ProductRow; fit: ShopFit }) {
  return (
    <>
      {fit.reviews && <td data-label="Reviews" className="num">{count(row.reviews)}</td>}
      {fit.reviews && <td data-label="Score" className="num">{row.score === undefined ? '\u2013' : row.score.toFixed(1)}</td>}
      {fit.catalog && <td data-label="Details filled" className="num">{percent(row.completeness)}</td>}
    </>
  );
}

function ProductHead({ fit, gaps, risk }: { fit: ShopFit; gaps: boolean; risk?: string }) {
  return (
    <thead><tr>{gaps && <th scope="col"><span className="visually-hidden">Select</span></th>}<th scope="col">Product</th><th scope="col" className="num">Sold</th><th scope="col" className="num">Revenue</th>{fit.reviews && <><th scope="col" className="num">Reviews</th><th scope="col" className="num">Score</th></>}{fit.catalog && <th scope="col" className="num">Details filled</th>}{risk && <th scope="col" className="wrap-head" title={risk}>Bad review risk</th>}{gaps && <><th scope="col">Gaps</th><th scope="col">Next action</th></>}</tr></thead>
  );
}

function GapCells({ row }: { row: ProductRow }) {
  return (
    <>
      <td data-label="Gaps" className={row.flags.length === 0 ? 'empty-cell' : undefined}><span className="chip-row">{row.flags.map((f) => <Chip key={f} tone={FLAGS[f]?.tone ?? 'warning'}>{FLAGS[f]?.label ?? f}</Chip>)}</span></td>
      <td data-label="Next action" className={row.next ? undefined : 'empty-cell'}>{row.next?.label ?? ''}</td>
    </>
  );
}

function ProductTable({ rows, fit, picked, onToggle, decider }: { rows: ProductRow[]; fit: ShopFit; picked: Set<string>; onToggle: (id: string) => void; decider?: string }) {
  const risk = rows.some((r) => r.risk !== undefined) ? hintRisk(decider) : undefined;
  const gaps = hasGaps(rows);
  const width = (gaps ? 6 : 3) + [risk !== undefined, fit.reviews, fit.reviews, fit.catalog].filter(Boolean).length;
  return (
    <div className="table-wrap" tabIndex={0} role="region" aria-label="Products table">
      <table className="data-table product-table">
        <caption className="visually-hidden">Products</caption>
        <ProductHead fit={fit} gaps={gaps} risk={risk} />
        <tbody>
          {rows.map((r) => <ProductLine key={r.product} row={r} fit={fit} gaps={gaps} selected={picked.has(r.product)} onToggle={() => onToggle(r.product)} risk={risk} />)}
          {rows.length === 0 && <tr><td colSpan={width} className="table-empty">No product matches.</td></tr>}
        </tbody>
      </table>
    </div>
  );
}

function Pager({ data, query, onChange }: { data: DatasetProducts; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  const last = Math.min(data.offset + data.rows.length, data.total);
  return (
    <div className="pager">
      <span className="muted">{data.total === 0 ? 'No products' : `${count(data.offset + 1)}\u2013${count(last)} of ${count(data.total)}`}</span>
      <Button variant="text" disabled={query.offset === 0} onClick={() => onChange({ ...query, offset: Math.max(0, query.offset - query.limit) })}>Previous</Button>
      <Button variant="text" disabled={last >= data.total} onClick={() => onChange({ ...query, offset: query.offset + query.limit })}>Next</Button>
    </div>
  );
}

function useBlockedCampaign(id: string, chosen: ProductRow[]): string | undefined {
  const campaign = useActions(id).data?.actions.find((a) => a.id === pickCampaign(chosen));
  return campaign?.state === 'blocked' ? campaign.blocked : undefined;
}

function BulkBar({ id, rows, picked, onDone }: { id: string; rows: ProductRow[]; picked: Set<string>; onDone: () => void }) {
  const start = useStartAction(id);
  const notify = useSnackbar();
  const blocked = useBlockedCampaign(id, rows.filter((r) => picked.has(r.product)));
  const run = () => start.mutate(
    { actionId: pickCampaign(rows.filter((r) => picked.has(r.product))), body: { cadence: 'daily', products: [...picked] } },
    { onSuccess: (a) => { notify(`${a.title}: running for ${count(picked.size)} products`); onDone(); }, onError: (e) => notify(`Could not start: ${describeProblem(e)}`) },
  );
  return (
    <div className={picked.size > 0 ? 'bulk-bar active' : 'bulk-bar'} aria-live="polite">
      <span>{picked.size === 0 ? 'Select products to ask their buyers.' : `${count(picked.size)} selected`}</span>
      <Button icon="play" variant={blocked ? 'outlined' : 'filled'} disabled={picked.size === 0 || start.isPending || blocked !== undefined} onClick={run}>Start campaign for selected</Button>
      {blocked && <span className="action-blocked">Can't start yet: {blocked}</span>}
    </div>
  );
}

function Workbench({ id, data, query, onChange }: { id: string; data: DatasetProducts; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const toggle = (p: string) => setPicked((old) => { const next = new Set(old); if (!next.delete(p)) next.add(p); return next; });
  const decider = useActions(id).data?.actions.find((a) => a.id === WATCH_ACTION)?.decider;
  const fit = fitShop(data);
  return (
    <>
      <FilterChips data={data} fit={fit} query={query} onChange={onChange} />
      <Toolbar fit={fit} query={query} onChange={onChange} />
      <Card label="Product list">
        <ProductTable rows={data.rows} fit={fit} picked={picked} onToggle={toggle} decider={decider} />
        <Pager data={data} query={query} onChange={onChange} />
      </Card>
      {hasGaps(data.rows)
        ? <BulkBar id={id} rows={data.rows} picked={picked} onDone={() => setPicked(new Set())} />
        : <p className="muted">No product here has a gap CEAP can act on, so there is no campaign to start from this list.</p>}
    </>
  );
}

export function Products() {
  const { id = '' } = useParams();
  const [query, setQuery] = useState<ProductQuery>(FIRST_PAGE);
  const products = useProducts(id, query);
  if (products.isPending) return <Skeleton label="Loading products" />;
  if (products.isError) return <NotReady what="The product list" error={products.error} onRetry={() => void products.refetch()} />;
  const data = products.data;
  if (data.state !== 'ready') return <NotReady what="The product list" reason={describeState(data.state, data.reason)} />;
  return (
    <div className="data-page">
      <PageHeader title="Products" subtitle={`${count(data.filters.find((f) => f.filter === 'all')?.count ?? data.total)} products, one row each.`} />
      <Workbench id={id} data={data} query={query} onChange={setQuery} />
    </div>
  );
}
