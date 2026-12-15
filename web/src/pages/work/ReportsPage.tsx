import { EmptyState, PageHeader } from '../../ui/Surfaces';

export function ReportsPage() {
  return (
    <div className="page">
      <PageHeader title="Reports" subtitle="Decision memos and reports built from pinned numbers, so every number keeps its source." />
      <EmptyState icon="reports" title="No memos or reports yet" text="Memos and reports come next. Until then, every number on a Pipeline page links to its source: click it." />
    </div>
  );
}
