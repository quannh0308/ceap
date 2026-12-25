const svg = (fill: string) => `data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="${fill}"/></svg>`)}`;
const heat = svg('#ff7043');

export const CONFUSION_CARD = {
  ref: 'fixture-classes@fixture', title: 'Fixture classes', kind: 'classifier',
  verdict: { state: 'beats', text: 'It names the right class more often than the most common class does.', measure: 'share named right', model: 0.81, baseline: 0.42, baselineName: 'the most common class' },
  chart: { kind: 'confusion', source: 'the judge step test rows', confusion: { labels: ['alpha', 'beta', 'other'], counts: [[50, 4, 2], [6, 31, 3], [1, 2, 11]] } },
  absent: [],
};

export const SALIENCY_CARD = {
  ref: 'fixture-images@fixture', title: 'Fixture images', kind: 'classifier',
  verdict: { state: 'even', text: 'It is not clearly better than the baseline.', measure: 'share named right', model: 0.6, baseline: 0.58, baselineName: 'the most common class' },
  chart: { kind: 'saliency', source: 'the judge step test rows', images: ['#90caf9', '#a5d6a7', '#fff59d'].map((c, i) => ({ key: `object-${i + 1}`, label: i === 0 ? 'alpha' : 'beta', score: 0.9 - i * 0.2, thumbnail: svg(c), heatmap: heat })) },
  absent: [],
};

export const CLIP_CARD = {
  ref: 'fixture-clips@fixture', title: 'Fixture clips', kind: 'classifier',
  verdict: { state: 'no_baseline', text: 'No baseline was recorded for this model.' },
  chart: { kind: 'clip_frames', source: 'the judge step test rows', clips: [1, 2].map((n) => ({ key: `clip-${n}`, label: 'event', score: 0.7 / n,
    frames: [0, 4, 8, 12].map((at, i) => ({ atSeconds: at + n, thumbnail: svg(i === 2 ? '#ce93d8' : '#b0bec5'), weight: i === 2 ? 0.55 : 0.15 })) })) },
  absent: [{ block: 'drivers', reason: 'A fine-tuned network records no feature weights.' }],
};

export const CHART_CARDS = [CONFUSION_CARD, SALIENCY_CARD, CLIP_CARD];
