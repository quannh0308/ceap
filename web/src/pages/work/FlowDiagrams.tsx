import { useId, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { AwsIcon } from '../../ui/AwsIcon';
import { columnsOf, describeDiagram, serviceName, stageAnchor, stagesOf, touchedBy, type Diagram, type DiagramNode } from './flowDiagram';
import type { Flow } from './queries';

function jumpTo(id: string) {
  const el = document.getElementById(id);
  el?.scrollIntoView?.({ block: 'start' });
  el?.focus?.({ preventScroll: true });
}

/** StageDiagram draws a recipe flow's business stages in order with their outcomes, no AWS names; a stage opens the
 * card that explains it. */
export function StageDiagram({ flow }: { flow: Flow }) {
  const stages = stagesOf(flow);
  if (stages.length === 0) return null;
  return (
    <ol className="stage-diagram" aria-label={`Stages of ${flow.title}`}>
      {stages.map((st, i) => (
        <li key={`${st.group.group}-${i}`} className={`stage-node stage-${st.tone}`}>
          <a href={`#${stageAnchor(flow.id, i)}`} onClick={(e) => { e.preventDefault(); jumpTo(stageAnchor(flow.id, i)); }}>
            <span className="stage-title">{st.group.title}</span>
            {st.lines.map((l) => <span key={l.name} className="stage-line" title={l.name}>{l.outcome}</span>)}
          </a>
        </li>
      ))}
    </ol>
  );
}

interface Line { x1: number; y1: number; x2: number; y2: number; verb: string; proposed: boolean; key: string }

/** edgeLine is where one edge runs between the two boxes it joins, side to side, or nothing when a box is not laid out. */
function edgeLine(e: Diagram['edges'][number], a: DOMRect | undefined, b: DOMRect | undefined, origin: DOMRect, state: Map<string, string>): Line | undefined {
  if (e.verb === 'next' || !a || !b || a.width === 0) return undefined;
  const leftToRight = a.left < b.left;
  return {
    x1: (leftToRight ? a.right : a.left) - origin.left, y1: a.top + a.height / 2 - origin.top,
    x2: (leftToRight ? b.left : b.right) - origin.left, y2: b.top + b.height / 2 - origin.top,
    verb: e.verb, proposed: state.get(e.from) === 'proposed' || state.get(e.to) === 'proposed', key: `${e.from}>${e.to}>${e.verb}`,
  };
}

/** useEdges measures where each node sits and draws each edge between them, again when the diagram resizes. */
function useEdges(box: RefObject<HTMLDivElement | null>, d: Diagram): Line[] {
  const [lines, setLines] = useState<Line[]>([]);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return undefined;
    const measure = () => {
      const rect = (id: string) => el.querySelector<HTMLElement>(`[data-node="${CSS.escape(id)}"]`)?.getBoundingClientRect();
      const state = new Map(d.nodes.map((n) => [n.id, n.state]));
      const origin = el.getBoundingClientRect();
      setLines(d.edges.flatMap((e) => edgeLine(e, rect(e.from), rect(e.to), origin, state) ?? []));
    };
    measure();
    const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    ro?.observe(el);
    return () => ro?.disconnect();
  }, [box, d]);
  return lines;
}

function NodeText({ n, label, who }: { n: DiagramNode; label?: string; who?: string }) {
  const notes = [n.role === 'step' ? undefined : n.detail, who].filter(Boolean);
  return (
    <span className="arch-node-text">
      <span className="arch-node-name">{n.name}</span>
      <span className="arch-node-kind">{label ?? serviceName(n.service)}{n.state === 'proposed' ? ' · proposed' : ''}</span>
      {notes.map((t) => <span key={t} className="arch-node-who">{t}</span>)}
    </span>
  );
}

function Node({ n, label, target, who }: { n: DiagramNode; label?: string; target?: string; who?: string }) {
  const body = <><AwsIcon name={n.service || 'gear'} size={28} /><NodeText n={n} label={label} who={who} /></>;
  const cls = `arch-node arch-${n.role}${n.state === 'proposed' ? ' arch-proposed' : ''}`;
  if (target) return <a className={cls} data-node={n.id} href={`#${target}`} onClick={(e) => { e.preventDefault(); jumpTo(target); }}>{body}</a>;
  return <div className={cls} data-node={n.id}>{body}</div>;
}

/** ArchDiagram draws a recipe flow as an AWS architecture diagram from its recorded diagram: the state machine as a
 * group with its steps in order, what ran the steps on the left, and the resources they read and wrote on the right,
 * each with its official icon and real name; anything no run record names is dashed and marked proposed. */
export function ArchDiagram({ flow, rowAnchor }: { flow: Flow; rowAnchor: (step: number) => string }) {
  const d = flow.diagram;
  const box = useRef<HTMLDivElement | null>(null);
  const lines = useEdges(box, d ?? { machineState: 'proposed', nodes: [], edges: [] });
  if (!d || d.nodes.length === 0) return null;
  const cols = columnsOf(d);
  return (
    <figure className="arch-diagram">
      <div className="arch-scroll" tabIndex={0} role="group" aria-label={`Architecture of ${flow.title}`}>
        <div className="arch-canvas" ref={box}>
          <EdgeLayer lines={lines} />
          <Column d={d} title="Runs the steps" nodes={cols.compute} empty="No run record names what ran a step." kind="compute" />
          <Machine d={d} steps={cols.steps} rowAnchor={rowAnchor} />
          <Column d={d} title="Reads and writes" nodes={cols.data} empty="No run record names a resource the steps touched." kind="data" />
        </div>
      </div>
      <Legend />
      <details className="arch-text">
        <summary>The diagram in words</summary>
        <ul>{describeDiagram(d).map((t) => <li key={t}>{t}</li>)}</ul>
      </details>
    </figure>
  );
}

function EdgeLayer({ lines }: { lines: Line[] }) {
  const marker = `arch-arrow-${useId().replace(/:/g, '')}`;
  return (
    <svg className="arch-edges" aria-hidden="true" focusable="false">
      <defs>
        <marker id={marker} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
          <path d="M0,0 L10,5 L0,10 z" fill="currentColor" />
        </marker>
      </defs>
      {lines.map((l) => (
        <line key={l.key} x1={l.x1} y1={l.y1} x2={l.x2} y2={l.y2} className={`arch-edge arch-edge-${l.verb}${l.proposed ? ' arch-edge-proposed' : ''}`} markerEnd={`url(#${marker})`} />
      ))}
    </svg>
  );
}

function Column({ d, title, nodes, empty, kind }: { d: Diagram; title: string; nodes: DiagramNode[]; empty: string; kind: string }) {
  return (
    <div className={`arch-col arch-col-${kind}`}>
      <p className="arch-col-title">{title}</p>
      {nodes.map((n) => <Node key={n.id} n={n} who={touchedBy(d, n)} />)}
      {nodes.length === 0 && <p className="muted">{empty}</p>}
    </div>
  );
}

function Machine({ d, steps, rowAnchor }: { d: Diagram; steps: DiagramNode[]; rowAnchor: (step: number) => string }) {
  return (
    <div className={`arch-machine${d.machineState === 'proposed' ? ' arch-proposed' : ''}`}>
      <p className="arch-machine-title"><AwsIcon name="sfn" size={20} /> {d.machine ? <>{serviceName('sfn')} <code>{d.machine}</code></> : 'Steps'}</p>
      <ol className="arch-steps">
        {steps.map((n) => <li key={n.id}><Node n={n} label={`${(n.step ?? 0) + 1}. ${ranWords(n)}`} target={rowAnchor(n.step ?? 0)} /></li>)}
      </ol>
    </div>
  );
}

/** ranWords says what ran a step node, or why nothing is named: the run never reached it, or its record names nothing. */
function ranWords(n: DiagramNode): string {
  if (n.service) return `on ${serviceName(n.service)}`;
  return n.detail === 'not run' ? 'did not run' : 'not recorded';
}

function Legend() {
  return (
    <figcaption className="arch-legend">
      <span><span className="arch-key arch-key-runs" /> runs</span>
      <span><span className="arch-key arch-key-reads" /> reads</span>
      <span><span className="arch-key arch-key-writes" /> writes</span>
      <span><span className="arch-key arch-key-proposed" /> proposed: in the recipe, no run record names it</span>
    </figcaption>
  );
}
