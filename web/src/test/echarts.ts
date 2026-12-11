import { vi } from 'vitest';

export interface FakeChart {
  el: HTMLElement;
  theme: unknown;
  options: Record<string, unknown>[];
  resize: ReturnType<typeof vi.fn>;
  dispose: ReturnType<typeof vi.fn>;
}

export const charts: FakeChart[] = [];

export function initFake(el: HTMLElement, theme: unknown): FakeChart & { setOption: (o: Record<string, unknown>) => void } {
  const chart = { el, theme, options: [] as Record<string, unknown>[], resize: vi.fn(), dispose: vi.fn() };
  charts.push(chart);
  return { ...chart, setOption: (o) => chart.options.push(o) };
}
