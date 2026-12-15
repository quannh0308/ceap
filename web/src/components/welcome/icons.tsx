const PATHS: Record<string, string> = {
  shield: 'M12 1 3 5v6c0 5.6 3.8 10.7 9 12 5.2-1.3 9-6.4 9-12V5l-9-4zm-1 16-4-4 1.4-1.4 2.6 2.6 5.6-5.6L18 10l-7 7z',
  tag: 'M17.6 5.8A2 2 0 0 0 16 5H5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h11c.7 0 1.3-.3 1.6-.8L22 12l-4.4-6.2z',
  chat: 'M20 2H4a2 2 0 0 0-2 2v18l4-4h14a2 2 0 0 0 2-2V4a2 2 0 0 0-2-2zM6 9h12v2H6V9zm8 5H6v-2h8v2zm4-6H6V6h12v2z',
  pipe: 'M2 9h5v6H2V9zm7.5 0h5v6h-5V9zM17 9h5v6h-5V9zM7 11h2.5v2H7v-2zm7.5 0H17v2h-2.5v-2z',
  star: 'M12 17.3 18.2 21l-1.6-7 5.4-4.8-7.2-.6L12 2 9.2 8.6 2 9.2 7.5 14l-1.7 7z',
  cloud: 'M19.4 10A7.5 7.5 0 0 0 5.4 8 6 6 0 0 0 6 20h13a5 5 0 0 0 .4-10z',
  lock: 'M18 8h-1V6A5 5 0 0 0 7 6v2H6a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V10a2 2 0 0 0-2-2zM9 6a3 3 0 0 1 6 0v2H9V6zm3 11a2 2 0 1 1 0-4 2 2 0 0 1 0 4z',
  person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm0 2c-2.7 0-8 1.3-8 4v2h16v-2c0-2.7-5.3-4-8-4z',
  meter: 'M12 4a10 10 0 0 0-8.7 15h17.4A10 10 0 0 0 12 4zm1.4 10.4a2 2 0 0 1-2.8-2.8L17 8l-3.6 6.4z',
  list: 'M3 13h2v-2H3v2zm0 4h2v-2H3v2zm0-8h2V7H3v2zm4 4h14v-2H7v2zm0 4h14v-2H7v2zM7 7v2h14V7H7z',
  split: 'M14 4l2.3 2.3-2.9 2.9 1.4 1.4 2.9-2.9L20 10V4h-6zm-4 0H4v6l2.3-2.3 4.7 4.7V20h2v-8.4L7.7 6.3 10 4z',
  pause: 'M6 19h4V5H6v14zm8-14v14h4V5h-4z',
  play: 'M8 5v14l11-7z',
  replay: 'M12 5V1L7 6l5 5V7a6 6 0 1 1-6 6H4a8 8 0 1 0 8-8z',
};

export function WelcomeIcon({ name, size = 24 }: { name: string; size?: number }) {
  return (
    <svg className="wl-icon" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true" focusable="false">
      <path d={PATHS[name] ?? PATHS.star} fill="currentColor" />
    </svg>
  );
}
