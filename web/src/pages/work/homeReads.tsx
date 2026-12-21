import { createContext, useContext, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocation } from 'react-router-dom';
import { useApi } from '../../api/context';
import { useDatasets, useProgramList } from '../../api/queries';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { useSharedWithMe } from '../../lib/shared';
import { isTestCopy } from '../../lib/testData';
import { useUnit } from '../../lib/unit';
import { groupFamilies } from '../data/families';

type DatasetSummary = components['schemas']['DatasetSummary'];
type ProgramSummary = components['schemas']['ProgramSummary'];

/** HOME_READ_MS is how long a part the Home read brought stays fresh, so the page does not read it again one by one. */
export const HOME_READ_MS = 60_000;

export interface HomeIds {
  mains: string[];
  ready: string[];
  grown: string[];
}

/** pickHomeIds names what Home reads: the family mains for pipelines and proposals, and the caller's own datasets for needs and insights. */
export function pickHomeIds(datasets: DatasetSummary[], programs: ProgramSummary[], shared: { has: (id: string) => boolean }): HomeIds {
  const mine = datasets.filter((d) => !shared.has(d.id) && !isTestCopy(d.id));
  const confirmed = datasets.filter((d) => d.status === 'READY' && d.confirmed !== false && !isTestCopy(d.id));
  const mains = groupFamilies(confirmed, programs).flatMap((g) => (g.main ? [g.main] : g.members.map((m) => m.id))).filter((id) => !shared.has(id));
  return { mains, ready: mine.map((d) => d.id), grown: mine.filter((d) => d.version > 1).map((d) => d.id) };
}

export interface HomeReadsState {
  active: boolean;
  waiting: boolean;
}

const HomeReadsContext = createContext<HomeReadsState>({ active: false, waiting: false });

export function useHomeReads(): HomeReadsState {
  return useContext(HomeReadsContext);
}

/** HomeReadsProvider reads the parts Home lists in one call and puts each part in the cache, so Home settles without a request per dataset. */
export function HomeReadsProvider({ children }: { children: ReactNode }) {
  const active = useLocation().pathname === '/';
  const api = useApi();
  const client = useQueryClient();
  const unit = useUnit();
  const datasets = useDatasets(unit);
  const programs = useProgramList(unit);
  const shared = useSharedWithMe();
  const listed = datasets.isSuccess && programs.isSuccess;
  const ids = listed ? pickHomeIds(datasets.data.items, programs.data.items, shared) : { mains: [], ready: [], grown: [] };
  const reads = useQuery({
    queryKey: ['home-reads', unit ?? '', ids],
    enabled: active && listed,
    staleTime: HOME_READ_MS,
    retry: false,
    queryFn: async () => {
      const out = readData(await api.GET('/home', {
        params: { query: { pipelines: ids.mains, insights: ids.grown, needs: ids.ready, proposals: ids.mains } },
        querySerializer: { array: { style: 'form', explode: false } },
      }));
      for (const p of out.pipelines) client.setQueryData(['pipeline', p.id], p);
      for (const i of out.insights) client.setQueryData(['insights', i.id], i);
      for (const n of out.needs) client.setQueryData(['needs', n.id], n);
      for (const p of out.proposals) client.setQueryData(['open-proposals', p.id], p);
      return out;
    },
  });
  const waiting = active && (!listed || reads.isLoading);
  return <HomeReadsContext.Provider value={{ active, waiting }}>{children}</HomeReadsContext.Provider>;
}
