import { useEffect, useRef, type KeyboardEvent, type ReactNode } from 'react';
import { Button } from './Button';

interface DialogProps {
  title: string;
  open: boolean;
  confirmLabel: string;
  onConfirm: () => void;
  onClose: () => void;
  busy?: boolean;
  children: ReactNode;
}

function trapFocus(e: KeyboardEvent<HTMLDivElement>, onClose: () => void) {
  if (e.key === 'Escape') {
    onClose();
    return;
  }
  if (e.key !== 'Tab') return;
  const items = e.currentTarget.querySelectorAll<HTMLElement>('button:not([disabled]), [href], input, select, textarea');
  const first = items[0];
  const last = items[items.length - 1];
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault();
    first.focus();
  }
}

export function Dialog({ title, open, confirmLabel, onConfirm, onClose, busy, children }: DialogProps) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (open) box.current?.querySelector<HTMLElement>('button')?.focus();
  }, [open]);
  if (!open) return null;
  return (
    <div className="scrim" onClick={onClose}>
      <div ref={box} role="dialog" aria-modal="true" aria-labelledby="dialog-title" className="dialog"
        onClick={(e) => e.stopPropagation()} onKeyDown={(e) => trapFocus(e, onClose)}>
        <h2 id="dialog-title" className="dialog-title">{title}</h2>
        <div className="dialog-body">{children}</div>
        <div className="dialog-actions">
          <Button variant="text" onClick={onClose}>Cancel</Button>
          <Button onClick={onConfirm} disabled={busy}>{confirmLabel}</Button>
        </div>
      </div>
    </div>
  );
}
