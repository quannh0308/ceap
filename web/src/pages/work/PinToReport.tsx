import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { useReports, useSaveReport, type ReportBlock } from './docQueries';

export const NEW_REPORT_TITLE = 'New report';

function useAppend() {
  const api = useApi();
  const save = useSaveReport();
  return {
    save,
    append: async (id: string | null, block: ReportBlock) => {
      if (!id) return save.mutateAsync({ title: NEW_REPORT_TITLE, blocks: [block] });
      const r = readData(await api.GET('/reports/{id}', { params: { path: { id } } }));
      return save.mutateAsync({ id, title: r.title, blocks: [...r.blocks, block] });
    },
  };
}

export function PinToReport({ block }: { block: ReportBlock }) {
  const [open, setOpen] = useState(false);
  const [done, setDone] = useState<{ id: string; title: string } | null>(null);
  const reports = useReports();
  const { save, append } = useAppend();
  const pick = async (id: string | null) => {
    const r = await append(id, block);
    setDone({ id: r.id, title: r.title });
    setOpen(false);
  };
  return (
    <div className="pin-to-report">
      <Button variant="text" icon="add" aria-expanded={open} onClick={() => setOpen((o) => !o)}>Pin to report</Button>
      {open && (
        <ul className="pin-menu" role="menu" aria-label="Pin to which report">
          {(reports.data?.items ?? []).slice(0, 6).map((r) => <li key={r.id}><button type="button" role="menuitem" className="text-link" onClick={() => void pick(r.id)}>{r.title} <span className="muted">({count(r.blocks)} {r.blocks === 1 ? 'block' : 'blocks'}, saved {dateTime(r.savedAt)})</span></button></li>)}
          <li><button type="button" role="menuitem" className="text-link" onClick={() => void pick(null)}>Start a new report</button></li>
        </ul>
      )}
      {save.isPending && <span className="muted" role="status">Adding the block</span>}
      {done && <p role="status" className="muted">Added to <Link to={`/reports/${done.id}`}>{done.title}</Link>.</p>}
    </div>
  );
}
