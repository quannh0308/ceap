import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem, PageHeader, Skeleton } from '../../ui/Surfaces';
import { FIRST_PAGE, useProducts, useStartAction, type DatasetProducts, type ProductQuery, type ProductRow } from './homeQueries';
import { FILTERS, FLAGS, SORTS } from './homeWords';
import { describeState, NotReady } from './NotReady';

const DOLLARS = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 });

function dollars(n: number): string {
  return DOLLARS.format(n);
}

export function shortProduct(id: string): string {
  return id.length > 12 ? `\u2026${id.slice(-6)}` : id;
}

export function pickCampaign(rows: ProductRow[]): string {
  const ids = rows.map((r) => r.next?.actionId).filter((a): a is string => a?.startsWith('campaign-') ?? false);
  const tally = new Map<string, number>();
  ids.forEach((a) => tally.set(a, (tally.get(a) ?? 0) + 1));
  return [...tally].sort((a, b) => b[1] - a[1])[0]?.[0] ?? 'campaign-reviews';
}

function FilterChips({ data, query, onChange }: { data: DatasetProducts; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  return (
    <div className="chip-row" aria-label="Filters">
      {data.filters.map((f) => (
        <Chip key={f.filter} selected={query.filter === f.filter} onClick={() => onChange({ ...query, filter: f.filter, offset: 0 })}>
          {FILTERS[f.filter] ?? f.filter} ({count(f.count)})
        </Chip>
      ))}
    </div>
  );
}

function Toolbar({ query, onChange }: { query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  const [text, setText] = useState(query.q);
  return (
    <form className="product-toolbar" role="search" onSubmit={(e) => { e.preventDefault(); onChange({ ...query, q: text.trim(), offset: 0 }); }}>
      <label className="field"><span>Search</span><input type="search" value={text} placeholder="Product or category" onChange={(e) => setText(e.target.value)} /></label>
      <label className="field"><span>Sort by</span>
        <select value={query.sort} onChange={(e) => onChange({ ...query, sort: e.target.value, offset: 0 })}>
          {Object.entries(SORTS).map(([value, text]) => <option key={value} value={value}>{text}</option>)}
        </select>
      </label>
    </form>
  );
}

function ProductLine({ row, selected, onToggle }: { row: ProductRow; selected: boolean; onToggle: () => void }) {
  return (
    <tr className={selected ? 'selected' : undefined}>
      <td><input type="checkbox" aria-label={`Select ${shortProduct(row.product)}`} checked={selected} onChange={onToggle} /></td>
      <th scope="row" data-label="Product"><span title={row.product}>{shortProduct(row.product)}</span><span className="muted product-category">{row.category}</span></th>
      <td data-label="Sold" className="num">{count(row.units)}</td>
      <td data-label="Revenue" className="num">{row.revenue === undefined ? '\u2013' : dollars(row.revenue)}</td>
      <td data-label="Reviews" className="num">{count(row.reviews)}</td>
      <td data-label="Score" className="num">{row.score === undefined ? '\u2013' : row.score.toFixed(1)}</td>
      <td data-label="Flags"><span className="chip-row">{row.flags.length === 0 ? <Chip tone="success">Complete</Chip> : row.flags.map((f) => <Chip key={f} tone={FLAGS[f]?.tone ?? 'warning'}>{FLAGS[f]?.label ?? f}</Chip>)}</span></td>
      <td data-label="Next action">{row.next?.label ?? 'None'}</td>
    </tr>
  );
}

function ProductTable({ rows, picked, onToggle }: { rows: ProductRow[]; picked: Set<string>; onToggle: (id: string) => void }) {
  return (
    <div className="table-wrap" tabIndex={0} role="region" aria-label="Products table">
      <table className="data-table product-table">
        <caption className="visually-hidden">Products</caption>
        <thead><tr><th scope="col"><span className="visually-hidden">Select</span></th><th scope="col">Product</th><th scope="col" className="num">Sold</th><th scope="col" className="num">Revenue</th><th scope="col" className="num">Reviews</th><th scope="col" className="num">Score</th><th scope="col">Flags</th><th scope="col">Next action</th></tr></thead>
        <tbody>
          {rows.map((r) => <ProductLine key={r.product} row={r} selected={picked.has(r.product)} onToggle={() => onToggle(r.product)} />)}
          {rows.length === 0 && <tr><td colSpan={8} className="table-empty">No product matches.</td></tr>}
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

function BulkBar({ id, rows, picked, onDone }: { id: string; rows: ProductRow[]; picked: Set<string>; onDone: () => void }) {
  const start = useStartAction(id);
  const notify = useSnackbar();
  const chosen = rows.filter((r) => picked.has(r.product));
  const run = () => start.mutate(
    { actionId: pickCampaign(chosen), body: { cadence: 'daily', products: [...picked] } },
    { onSuccess: (a) => { notify(`${a.title}: running for ${count(picked.size)} products`); onDone(); }, onError: (e) => notify(`Could not start: ${describeProblem(e)}`) },
  );
  return (
    <div className={picked.size > 0 ? 'bulk-bar active' : 'bulk-bar'} aria-live="polite">
      <span>{picked.size === 0 ? 'Select products to ask their buyers.' : `${count(picked.size)} selected`}</span>
      <Button icon="play" disabled={picked.size === 0 || start.isPending} onClick={run}>Start campaign for selected</Button>
    </div>
  );
}

function Workbench({ id, data, query, onChange }: { id: string; data: DatasetProducts; query: ProductQuery; onChange: (q: ProductQuery) => void }) {
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const toggle = (p: string) => setPicked((old) => { const next = new Set(old); if (!next.delete(p)) next.add(p); return next; });
  return (
    <>
      <FilterChips data={data} query={query} onChange={onChange} />
      <Toolbar query={query} onChange={onChange} />
      <Card label="Product list">
        <ProductTable rows={data.rows} picked={picked} onToggle={toggle} />
        <Pager data={data} query={query} onChange={onChange} />
      </Card>
      <BulkBar id={id} rows={data.rows} picked={picked} onDone={() => setPicked(new Set())} />
    </>
  );
}

export function Products() {
  const { id = '' } = useParams();
  const [query, setQuery] = useState<ProductQuery>(FIRST_PAGE);
  const products = useProducts(id, query);
  if (products.isPending) return <Skeleton label="Loading products" />;
  if (products.isError) return <NotReady what="The product list" />;
  const data = products.data;
  if (data.state !== 'ready') return <NotReady what="The product list" reason={describeState(data.state, data.reason)} />;
  return (
    <div className="data-page">
      <PageHeader title="Products" subtitle={`${count(data.filters.find((f) => f.filter === 'all')?.count ?? data.total)} products, one row each.`} />
      <Workbench id={id} data={data} query={query} onChange={setQuery} />
    </div>
  );
}
