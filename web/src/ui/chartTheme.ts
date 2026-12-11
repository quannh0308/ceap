import { useEffect, useState } from 'react';

export interface ChartColors {
  accent: string;
  muted: string;
  track: string;
  text: string;
  strong: string;
  line: string;
  tooltip: string;
  onTooltip: string;
}

export interface ChartType {
  family: string;
  label: number;
  body: number;
}

const DARK = '(prefers-color-scheme: dark)';

const FALLBACK: ChartColors = {
  accent: '#2e5bba',
  muted: '#757780',
  track: '#e1e2ec',
  text: '#44464f',
  strong: '#1a1b21',
  line: '#c5c6d0',
  tooltip: '#2f3036',
  onTooltip: '#f1f0f7',
};

const ROLES: Record<keyof ChartColors, string> = {
  accent: 'primary',
  muted: 'outline',
  track: 'surface-variant',
  text: 'on-surface-variant',
  strong: 'on-surface',
  line: 'outline-variant',
  tooltip: 'inverse-surface',
  onTooltip: 'inverse-on-surface',
};

function readVar(style: CSSStyleDeclaration, name: string): string {
  return style.getPropertyValue(name).trim();
}

export function readChartColors(root: Element = document.documentElement): ChartColors {
  const style = getComputedStyle(root);
  const entries = Object.entries(ROLES).map(([key, role]) => [key, readVar(style, `--md-sys-color-${role}`) || FALLBACK[key as keyof ChartColors]]);
  return Object.fromEntries(entries) as ChartColors;
}

export function readFontSize(font: string, rootPx = 16): number | null {
  const match = /(\d*\.?\d+)(rem|px)\s*\//.exec(font);
  if (!match) return null;
  const size = Number(match[1]);
  return match[2] === 'rem' ? size * rootPx : size;
}

export function readChartType(root: Element = document.documentElement): ChartType {
  const style = getComputedStyle(root);
  return {
    family: readVar(style, '--md-ref-typeface-plain') || 'Roboto, system-ui, sans-serif',
    label: readFontSize(readVar(style, '--md-sys-typescale-label-medium')) ?? 12,
    body: readFontSize(readVar(style, '--md-sys-typescale-body-medium')) ?? 14,
  };
}

function axis(colors: ChartColors, type: ChartType) {
  return {
    axisLine: { show: false },
    axisTick: { show: false },
    axisLabel: { color: colors.text, fontSize: type.label, fontFamily: type.family },
    splitLine: { lineStyle: { color: colors.line, type: [2, 4] } },
  };
}

export function buildChartTheme(colors: ChartColors, type: ChartType): Record<string, unknown> {
  return {
    color: [colors.accent, colors.muted],
    backgroundColor: 'transparent',
    textStyle: { fontFamily: type.family, fontSize: type.label, color: colors.text },
    categoryAxis: axis(colors, type),
    valueAxis: axis(colors, type),
    timeAxis: axis(colors, type),
    tooltip: {
      backgroundColor: colors.tooltip,
      borderWidth: 0,
      padding: [6, 10],
      textStyle: { color: colors.onTooltip, fontSize: type.body, fontFamily: type.family },
      extraCssText: 'border-radius: 4px; box-shadow: none;',
    },
  };
}

function readScheme(): 'light' | 'dark' {
  return typeof window.matchMedia === 'function' && window.matchMedia(DARK).matches ? 'dark' : 'light';
}

export function useColorScheme(): 'light' | 'dark' {
  const [scheme, setScheme] = useState(readScheme);
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return undefined;
    const query = window.matchMedia(DARK);
    const update = () => setScheme(query.matches ? 'dark' : 'light');
    query.addEventListener('change', update);
    return () => query.removeEventListener('change', update);
  }, []);
  return scheme;
}

export function useChartColors(): ChartColors {
  const scheme = useColorScheme();
  const [colors, setColors] = useState(readChartColors);
  useEffect(() => setColors(readChartColors()), [scheme]);
  return colors;
}
