import { useEffect, useRef } from 'react';
import { init, use } from 'echarts/core';
import { BarChart, LineChart } from 'echarts/charts';
import { AriaComponent, GridComponent, TooltipComponent } from 'echarts/components';
import { SVGRenderer } from 'echarts/renderers';
import type { ChartOption } from './chartOptions';
import { buildChartTheme, readChartColors, readChartType, useColorScheme } from './chartTheme';

use([BarChart, LineChart, AriaComponent, GridComponent, TooltipComponent, SVGRenderer]);

export interface ChartProps {
  option: ChartOption;
  label: string;
  height: number;
}

export function withAria(option: ChartOption, label: string): ChartOption {
  return { ...option, aria: { enabled: true, label: { description: label }, decal: { show: true } } };
}

export default function Chart({ option, label, height }: ChartProps) {
  const ref = useRef<HTMLDivElement>(null);
  const latest = useRef(option);
  latest.current = option;
  const scheme = useColorScheme();
  const key = JSON.stringify(option);
  useEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    const chart = init(el, buildChartTheme(readChartColors(), readChartType()), { renderer: 'svg' });
    chart.setOption(withAria(latest.current, label));
    const observer = new ResizeObserver(() => chart.resize());
    observer.observe(el);
    return () => {
      observer.disconnect();
      chart.dispose();
    };
  }, [key, label, scheme]);
  return <div ref={ref} className="chart" style={{ height }} />;
}
