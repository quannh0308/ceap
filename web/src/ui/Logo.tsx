export function Logo({ size = 28, className }: { size?: number; className?: string }) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 32 32" aria-hidden="true" focusable="false">
      <rect width="32" height="32" rx="7" fill="var(--md-sys-color-primary)" />
      <path d="M20.5 18.5A7.5 7.5 0 1 1 13 11H20.5" fill="none" stroke="var(--md-sys-color-on-primary)" strokeWidth="3.2" strokeLinecap="round" />
      <path d="M19.5 5.5 27.5 11 19.5 16.5z" fill="var(--md-sys-color-on-primary)" />
      <circle cx="13" cy="18.5" r="2.2" fill="var(--md-sys-color-on-primary)" />
    </svg>
  );
}
