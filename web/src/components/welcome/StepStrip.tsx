import { comingLabel, comingTasks, sourceUrl, type Step } from '../../content/story';

export function StepStrip({ steps }: { steps: Step[] }) {
  return (
    <ol className="wl-steps">
      {steps.map((s) => (
        <li key={s.title} className="wl-step">
          <span className="wl-step-title">{s.title}</span>
          <span className="wl-muted wl-step-short">{s.short}</span>
          {s.coming && <a className="wl-coming" href={sourceUrl(comingTasks)}>{comingLabel(s.coming)}</a>}
        </li>
      ))}
    </ol>
  );
}
