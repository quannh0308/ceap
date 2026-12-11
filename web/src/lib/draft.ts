export const DRAFT_KEY = 'ceap.draft';

export interface Draft {
  step: number;
  datasetId?: string;
  goal?: string;
  template?: string;
  specYaml?: string;
  gapsSql?: string;
  programId?: string;
  practiceRunId?: string;
}

type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

export function loadDraft(store: Store = localStorage): Draft {
  try {
    const raw = JSON.parse(store.getItem(DRAFT_KEY) ?? '') as Draft;
    return typeof raw.step === 'number' ? raw : { step: 0 };
  } catch {
    return { step: 0 };
  }
}

export function saveDraft(draft: Draft, store: Store = localStorage): void {
  store.setItem(DRAFT_KEY, JSON.stringify(draft));
}

export function clearDraft(store: Store = localStorage): void {
  store.removeItem(DRAFT_KEY);
}
