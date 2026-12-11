import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { DataTable } from '../components/DataTable';
import { SchemaProposal } from './SchemaProposal';
import { buildProfileRows, draftFromSchema, toggleName, type ColumnProfile, type Dataset, type SchemaDraft } from './schemaForm';

function ColumnRow({ column, draft, onChange }: { column: string; draft: SchemaDraft; onChange: (d: SchemaDraft) => void }) {
  return (
    <tr>
      <th>{column}</th>
      <td>
        <input aria-label={`${column} meaning`} value={draft.meanings[column] ?? ''} onChange={(e) => onChange({ ...draft, meanings: { ...draft.meanings, [column]: e.target.value } })} />
      </td>
      <td>
        <input type="checkbox" aria-label={`${column} is key`} checked={draft.entityKey.includes(column)} onChange={(e) => onChange({ ...draft, entityKey: toggleName(draft.entityKey, column, e.target.checked) })} />
      </td>
      <td>
        <input type="radio" name="time" aria-label={`${column} is time`} checked={draft.timeColumn === column} onChange={() => onChange({ ...draft, timeColumn: column })} />
      </td>
      <td>
        <input type="checkbox" aria-label={`${column} is PII`} checked={draft.piiColumns.includes(column)} onChange={(e) => onChange({ ...draft, piiColumns: toggleName(draft.piiColumns, column, e.target.checked) })} />
      </td>
    </tr>
  );
}

function ColumnForm({ id, version, columns, initial }: { id: string; version: number; columns: ColumnProfile[]; initial: SchemaDraft }) {
  const api = useApi();
  const client = useQueryClient();
  const [draft, setDraft] = useState(initial);
  const save = useMutation({
    mutationFn: async () => readData(await api.PATCH('/datasets/{id}/schema', { params: { path: { id } }, body: { version, ...draft } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['dataset', id] }),
  });
  const names = columns.map((c) => c.name);
  const rows = buildProfileRows(columns);
  return (
    <>
      <DataTable caption="Column profile" columns={names} rows={rows.shape} pii={[]} rowHeader="stat" />
      <DataTable caption="Column values" columns={names} rows={rows.values} pii={draft.piiColumns} rowHeader="stat" />
      <div className="table-scroll">
      <table>
        <caption>Column meaning</caption>
        <thead>
          <tr><th>Column</th><th>Meaning</th><th>Entity key</th><th>Time column</th><th>PII</th></tr>
        </thead>
        <tbody>
          {names.map((c) => <ColumnRow key={c} column={c} draft={draft} onChange={setDraft} />)}
        </tbody>
      </table>
      </div>
      <button onClick={() => save.mutate()} disabled={save.isPending}>Save the column table</button>
      {save.isError && <p role="alert">{save.error.message}</p>}
      {save.data && <p role="status">Schema: {save.data.status}</p>}
    </>
  );
}

type Connector = NonNullable<Dataset['connectors']>[number];

function ConnectorLine({ connector: c }: { connector: Connector }) {
  const run = c.lastRun;
  return (
    <li>
      {c.appId} ({c.schedule}): {run ? `last run ${run.status} at ${run.at}, version ${run.version}` : 'no run yet'}
      {run?.status === 'failed' && <span role="alert"> {run.reason}</span>}
    </li>
  );
}

function DatasetSummary({ dataset: d, columns }: { dataset: Dataset; columns?: ColumnProfile[] }) {
  return (
    <>
      <p>
        Version {d.version}: {d.status}, {d.rowCount} rows, schema {d.schema.status}
      </p>
      {d.reason && <p>Reason: {d.reason}</p>}
      {d.connectors && d.connectors.length > 0 && (
        <ul aria-label="Connectors">{d.connectors.map((c) => <ConnectorLine key={c.appId} connector={c} />)}</ul>
      )}
      {d.status !== 'READY' && <p>The profile shows when the dataset is READY.</p>}
      {d.status === 'READY' && <SchemaProposal schema={d.schema} />}
      {columns && <ColumnForm id={d.id} version={d.version} columns={columns} initial={draftFromSchema(d.schema)} />}
    </>
  );
}

export function DatasetPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const dataset = useQuery({ queryKey: ['dataset', id], queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })) });
  const ready = dataset.data?.status === 'READY';
  const profile = useQuery({
    queryKey: ['profile', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}/profile', { params: { path: { id } } })),
    enabled: ready,
  });
  return (
    <section>
      <h1>Stage 3: Confirm meaning of {id}</h1>
      {dataset.isError && <p role="alert">{dataset.error.message}</p>}
      {dataset.data && <DatasetSummary dataset={dataset.data} columns={profile.data?.columns} />}
    </section>
  );
}
