import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../api/context';
import type { Program } from '../api/queries';
import { readData } from '../api/result';
import { isProblems, programToYaml, yamlToProgram, type ProgramForm } from '../lib/programYaml';
import { describeSchedule, formatSchedule, parseSchedule, WEEKDAYS, type Cadence, type Schedule } from '../lib/schedule';
import { Button } from '../ui/Button';
import { Card, ErrorState } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';

function ScheduleForm({ program, form, onDone }: { program: Program; form: ProgramForm; onDone: () => void }) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  const [s, setS] = useState<Schedule>(parseSchedule(form.schedule));
  const save = useMutation({
    mutationFn: async () => readData(await api.POST('/programs', { body: { specYaml: programToYaml({ ...form, schedule: formatSchedule(s) }), gapsSql: program.gapsSql } })),
    onSuccess: (saved) => { snack(`Saved as version ${saved.version}.`); void client.invalidateQueries({ queryKey: ['program', program.id] }); onDone(); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Edit the schedule">
      <label className="field">How often<select value={s.cadence} onChange={(e) => setS({ ...s, cadence: e.target.value as Cadence })}>
        <option value="manual">Only when someone starts it</option><option value="daily">Every day</option><option value="weekly">Every week</option>
      </select></label>
      {s.cadence === 'weekly' && <label className="field">Day<select value={s.day} onChange={(e) => setS({ ...s, day: e.target.value })}>{WEEKDAYS.map((d) => <option key={d} value={d}>{d}</option>)}</select></label>}
      {s.cadence !== 'manual' && <label className="field">Time (UTC)<input type="time" value={s.time} onChange={(e) => setS({ ...s, time: e.target.value })} /></label>}
      {save.isError && <ErrorState error={save.error} />}
      <div className="toolbar"><Button type="submit" disabled={save.isPending}>Save</Button><Button variant="text" onClick={onDone}>Cancel</Button></div>
    </form>
  );
}

export function ScheduleCard({ program, now = new Date() }: { program: Program; now?: Date }) {
  const [editing, setEditing] = useState(false);
  const parsed = yamlToProgram(program.specYaml);
  if (isProblems(parsed)) return null;
  const edit = editing ? null : <Button variant="outlined" onClick={() => setEditing(true)}>Change schedule</Button>;
  return (
    <Card title="Schedule" actions={edit}>
      {editing ? <ScheduleForm program={program} form={parsed} onDone={() => setEditing(false)} /> : <p>{describeSchedule(parseSchedule(parsed.schedule), now)}</p>}
      <p className="muted">A person approves the first real run of each version. After that, scheduled runs start on their own and make a fresh list each time.</p>
    </Card>
  );
}
