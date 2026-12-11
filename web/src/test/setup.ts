import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach, vi } from 'vitest';
import { charts, initFake } from './echarts';

vi.mock('echarts/core', () => ({ init: initFake, use: () => undefined }));

class FakeResizeObserver {
  constructor(private readonly onResize: () => void) {}
  observe() {
    this.onResize();
  }
  disconnect() {}
}
vi.stubGlobal('ResizeObserver', FakeResizeObserver);

afterEach(() => {
  cleanup();
  charts.length = 0;
});
