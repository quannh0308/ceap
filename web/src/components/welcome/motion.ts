import { useEffect, useState, type RefObject } from 'react';

const REDUCE = '(prefers-reduced-motion: reduce)';

function reduceQuery(): MediaQueryList | null {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia(REDUCE) : null;
}

export function canObserve(): boolean {
  return typeof window !== 'undefined' && typeof window.IntersectionObserver === 'function';
}

export function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() => reduceQuery()?.matches ?? false);
  useEffect(() => {
    const query = reduceQuery();
    if (!query) return;
    const update = () => setReduced(query.matches);
    query.addEventListener('change', update);
    return () => query.removeEventListener('change', update);
  }, []);
  return reduced;
}

export function useInView(ref: RefObject<Element | null>, threshold = 0.3): boolean {
  const [inView, setInView] = useState(!canObserve());
  useEffect(() => {
    const el = ref.current;
    if (!el || !canObserve()) return;
    const observer = new IntersectionObserver((entries) => {
      const newest = entries[entries.length - 1];
      setInView(newest.isIntersecting);
    }, { threshold });
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref, threshold]);
  return inView;
}

export function useAnimates(): boolean {
  return !useReducedMotion() && canObserve();
}

export function usePlayedOnView(ref: RefObject<Element | null>): boolean {
  const animates = useAnimates();
  const inView = useInView(ref);
  const [played, setPlayed] = useState(!animates);
  useEffect(() => {
    if (!animates || inView) setPlayed(true);
  }, [animates, inView]);
  return played;
}

export function eased(progress: number): number {
  const p = Math.min(1, Math.max(0, progress));
  return p * p * (3 - 2 * p);
}

export function useCountUp(target: number, run: boolean, ms = 1400): number {
  const [value, setValue] = useState(run ? 0 : target);
  useEffect(() => {
    if (!run) {
      setValue(target);
      return;
    }
    let frame = 0;
    const start = performance.now();
    const tick = (now: number) => {
      const p = (now - start) / ms;
      setValue(Math.round(target * eased(p)));
      if (p < 1) frame = requestAnimationFrame(tick);
    };
    setValue(0);
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  }, [target, run, ms]);
  return value;
}

export function fmt(n: number): string {
  return n.toLocaleString('en-US');
}

export function pct(part: number, whole: number): number {
  return whole > 0 ? (part / whole) * 100 : 0;
}
