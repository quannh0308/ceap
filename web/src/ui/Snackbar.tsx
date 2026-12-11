import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react';

const SnackbarContext = createContext<(text: string) => void>(() => undefined);

export function SnackbarProvider({ children, timeoutMs = 5000 }: { children: ReactNode; timeoutMs?: number }) {
  const [text, setText] = useState<string | null>(null);
  const show = useCallback((next: string) => setText(next), []);
  useEffect(() => {
    if (text === null) return undefined;
    const timer = setTimeout(() => setText(null), timeoutMs);
    return () => clearTimeout(timer);
  }, [text, timeoutMs]);
  return (
    <SnackbarContext.Provider value={show}>
      {children}
      <div className="snackbar-host" aria-live="polite" role="status">
        {text && <div className="snackbar">{text}</div>}
      </div>
    </SnackbarContext.Provider>
  );
}

export function useSnackbar(): (text: string) => void {
  return useContext(SnackbarContext);
}
