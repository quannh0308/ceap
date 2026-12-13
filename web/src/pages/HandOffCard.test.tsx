import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Program, Run } from '../api/queries';
import { buildTestBatch, HANDOFF_FIELDS, HandOffCard, RunHandOff } from './HandOffCard';

const spec = ['program: win-back', 'actions:', '  - kind: hand_off', '    to: s3', '    format: jsonl', '    suggested: win_back_offer', 'receipts:', '  window_days: 3'].join('\n');
const program = { id: 'win-back', version: 1, specYaml: spec, gapsSql: '' } as unknown as Program;

describe('HandOffCard', () => {
  it('names the file, the fields and both receipt paths, and downloads a test batch', () => {
    const create = vi.fn(() => 'blob:test');
    const revoke = vi.fn();
    Object.assign(URL, { createObjectURL: create, revokeObjectURL: revoke });
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
    render(<HandOffCard program={program} />);
    expect(screen.getByText(/handoff\/win-back\/<run id>\.jsonl/)).toBeTruthy();
    expect(screen.getByText(/The control group is never in the file/)).toBeTruthy();
    expect(screen.getByText(/counts as unknown, never as sent/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Download a test batch' }));
    expect(create).toHaveBeenCalledOnce();
    expect(click).toHaveBeenCalledOnce();
    expect(revoke).toHaveBeenCalledWith('blob:test');
  });

  it('shows nothing for a program without a hand-off', () => {
    const { container } = render(<HandOffCard program={{ ...program, specYaml: 'actions:\n  - kind: ask\n' }} />);
    expect(container.textContent).toBe('');
  });
});

describe('buildTestBatch', () => {
  it('writes three made-up rows in the hand-off format', () => {
    const jsonl = buildTestBatch('win-back', 'jsonl', 'win_back_offer').trim().split('\n');
    expect(jsonl).toHaveLength(3);
    expect(Object.keys(JSON.parse(jsonl[0]))).toEqual(HANDOFF_FIELDS);
    expect(JSON.parse(jsonl[2]).subject).toBe('test-customer-3');
    const csv = buildTestBatch('win-back', 'csv', 'win_back_offer').trim().split('\n');
    expect(csv[0]).toBe(HANDOFF_FIELDS.join(','));
    expect(csv).toHaveLength(4);
  });
});

describe('RunHandOff', () => {
  const run = { runId: 'r1', programId: 'win-back', mode: 'live', startedAt: '2026-12-13T00:00:00Z', counts: { executed: 51, receipts: { sent: 38, skipped: 5, failed: 1 } } } as unknown as Run;

  it('links the run to its file and counts its receipts', () => {
    render(<RunHandOff run={run} specYaml={spec} now={Date.parse('2026-12-13T12:00:00Z')} />);
    expect(screen.getByText('51 in handoff/win-back/r1.jsonl (artifacts bucket).')).toBeTruthy();
    expect(screen.getByText('Receipts so far: 38 sent, 5 skipped, 1 failed, 7 pending.')).toBeTruthy();
  });

  it('shows nothing for a practice run or a program without a hand-off', () => {
    const practice = render(<RunHandOff run={{ ...run, mode: 'dry_run' } as Run} specYaml={spec} now={0} />);
    expect(practice.container.textContent).toBe('');
    const ask = render(<RunHandOff run={run} specYaml="actions: []" now={0} />);
    expect(ask.container.textContent).toBe('');
  });
});
