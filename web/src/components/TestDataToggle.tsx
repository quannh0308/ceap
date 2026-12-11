export function TestDataToggle({ checked, onChange, hidden }: { checked: boolean; onChange: (on: boolean) => void; hidden: number }) {
  return (
    <label className="test-toggle">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} /> Show test data
      {!checked && hidden > 0 && <span className="muted"> ({hidden} hidden)</span>}
    </label>
  );
}
