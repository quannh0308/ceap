import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { BrowserRouter, MemoryRouter, Navigate, Route, Routes, useParams } from 'react-router-dom';
import { ApiProvider } from './api/context';
import { SessionProvider } from './auth/session';
import type { PkceDeps } from './auth/pkce';
import { Layout } from './components/Layout';
import type { AppConfig } from './config';
import { AppPage } from './pages/AppPage';
import { AppsPage } from './pages/AppsPage';
import { DatasetPage } from './pages/DatasetPage';
import { DataPage } from './pages/DataPage';
import { Actions } from './pages/data/Actions';
import { Brain } from './pages/data/Brain';
import { ModelPage } from './pages/data/ModelPage';
import { Brief } from './pages/data/Brief';
import { Proposals } from './pages/data/Proposals';
import { Customers } from './pages/data/Customers';
import { DataHomeLayout } from './pages/data/DataHomeLayout';
import { Products } from './pages/data/Products';
import { Quality } from './pages/data/Quality';
import { StatusColumns } from './pages/data/StatusColumns';
import { Summary } from './pages/data/Summary';
import { HomePage } from './pages/HomePage';
import { NotFound } from './pages/NotFound';
import { NewProgramPage } from './pages/NewProgramPage';
import { ProgramPage } from './pages/ProgramPage';
import { ProgramsPage } from './pages/ProgramsPage';
import { RequestsPage } from './pages/RequestsPage';
import { RunPage } from './pages/RunPage';
import { SettingsPage } from './pages/SettingsPage';
import { SnackbarProvider } from './ui/Snackbar';
import { UploadPage } from './pages/UploadPage';
import { ModelHealthPage } from './pages/work/ModelHealth';
import { ModelViewPage } from './pages/work/ModelViewPage';
import { GapsPage, RemediesPage } from './pages/work/Remedy';
import { ModelsPage } from './pages/work/ModelsPage';
import { PipelinePage } from './pages/work/Pipeline';
import { Recipes } from './pages/data/Recipes';
import { RecipePage } from './pages/data/RecipePage';
import { ReportsPage } from './pages/work/ReportsPage';
import { AuditPage } from './pages/work/AuditPage';
import { MemoPage } from './pages/work/MemoPage';
import { ReportPage } from './pages/work/ReportPage';

export interface AppProps {
  config: AppConfig;
  initialToken?: string | null;
  initialPath?: string;
  deps?: PkceDeps;
}

function Redirect({ to }: { to: (id: string) => string }) {
  const { id = '' } = useParams();
  return <Navigate to={to(id)} replace />;
}

function renderDataHome() {
  return (
    <Route path="/data/:id" element={<DataHomeLayout />}>
      <Route index element={<Summary />} />
      <Route path="pipeline" element={<PipelinePage />} />
      <Route path="products" element={<Products />} />
      <Route path="customers" element={<Customers />} />
      <Route path="quality" element={<Quality />} />
      <Route path="actions" element={<Actions />} />
      <Route path="brain" element={<Brain />} />
      <Route path="models/:finder" element={<ModelPage />} />
      <Route path="recipes" element={<Recipes />} />
      <Route path="recipes/:rid" element={<RecipePage />} />
      <Route path="brief" element={<Brief />} />
      <Route path="proposals" element={<Proposals />} />
      <Route path="details" element={<Navigate to="tables" replace />} />
      <Route path="details/tables" element={<DatasetPage section="tables" />} />
      <Route path="details/columns" element={<DatasetPage section="columns" />} />
      <Route path="details/adds" element={<StatusColumns />} />
      <Route path="*" element={<Redirect to={(id) => `/data/${id}`} />} />
    </Route>
  );
}

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/" element={<HomePage />} />
        <Route path="/data" element={<DataPage />} />
        <Route path="/data/new" element={<UploadPage />} />
        {renderDataHome()}
        <Route path="/programs" element={<ProgramsPage />} />
        <Route path="/programs/new" element={<NewProgramPage />} />
        <Route path="/programs/requests" element={<RequestsPage />} />
        <Route path="/programs/:id" element={<ProgramPage />} />
        <Route path="/programs/:id/preview" element={<Redirect to={(id) => `/programs/${id}?tab=runs`} />} />
        <Route path="/programs/:id/actions" element={<Redirect to={(id) => `/programs/${id}?tab=setup`} />} />
        <Route path="/programs/:id/results" element={<Redirect to={(id) => `/programs/${id}`} />} />
        <Route path="/runs/:id" element={<RunPage />} />
        <Route path="/apps" element={<AppsPage />} />
        <Route path="/apps/:id" element={<AppPage />} />
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="/settings/:section" element={<SettingsPage />} />
        <Route path="/datasets" element={<Navigate to="/data" replace />} />
        <Route path="/datasets/new" element={<Navigate to="/data/new" replace />} />
        <Route path="/datasets/:id" element={<Redirect to={(id) => `/data/${id}`} />} />
        <Route path="/models" element={<ModelsPage />} />
        <Route path="/models/:name" element={<ModelViewPage />} />
        <Route path="/models/:name/health" element={<ModelHealthPage />} />
        <Route path="/models/:name/gaps" element={<GapsPage />} />
        <Route path="/models/:name/remedy" element={<RemediesPage />} />
        <Route path="/settings/models" element={<Navigate to="/models" replace />} />
        <Route path="/reports" element={<ReportsPage />} />
        <Route path="/reports/memos/:id" element={<MemoPage />} />
        <Route path="/reports/:id" element={<ReportPage />} />
        <Route path="/audit" element={<AuditPage />} />
        <Route path="/tokens" element={<Navigate to="/settings/agents" replace />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}

/** A read stays fresh for READ_FRESH_MS, so moving between pages does not read the side menu and lists again; every
 * write marks the side menu counts stale. */
export const READ_FRESH_MS = 30_000;

const NAV_PARTS = new Set(['pipeline', 'flows', 'data-brief', 'data-proposals', 'data-products', 'data-customers', 'data-actions', 'data-brain']);
const NAV_SETTLE_MS = 5_000;

export function createQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: READ_FRESH_MS, refetchOnWindowFocus: false } },
    queryCache: new QueryCache({ onSuccess: (_data, query) => refreshNav(client, query) }),
    mutationCache: new MutationCache({ onSuccess: () => void client.invalidateQueries({ queryKey: ['data-nav'] }) }),
  });
  return client;
}

/** refreshNav reads a family's side menu counts again when a page read one of its parts newer than the counts. */
function refreshNav(client: QueryClient, query: { queryKey: readonly unknown[]; state: { dataUpdatedAt: number; dataUpdateCount: number } }) {
  const id = navFamilyOf(query.queryKey);
  if (!id) return;
  const nav = client.getQueryState(['data-nav', id]);
  if (!nav?.dataUpdatedAt || query.state.dataUpdatedAt <= nav.dataUpdatedAt) return;
  if (query.state.dataUpdateCount > 1 || query.state.dataUpdatedAt - nav.dataUpdatedAt > NAV_SETTLE_MS) void client.invalidateQueries({ queryKey: ['data-nav', id] });
}

/** navFamilyOf is the family whose side menu counts a read feeds, or undefined for a read that feeds none. */
function navFamilyOf(key: readonly unknown[]): string | undefined {
  const [part, id] = key;
  return typeof part === 'string' && NAV_PARTS.has(part) && typeof id === 'string' ? id : undefined;
}

export function App({ config, initialToken, initialPath, deps }: AppProps) {
  const [queryClient] = useState(createQueryClient);
  const token = config.demo ? 'demo' : initialToken;
  const routes = <AppRoutes />;
  return (
    <QueryClientProvider client={queryClient}>
      <SessionProvider config={config} initialToken={token} deps={deps}>
        <ApiProvider config={config}>
          <SnackbarProvider>
            {initialPath ? <MemoryRouter initialEntries={[initialPath]}>{routes}</MemoryRouter> : <BrowserRouter>{routes}</BrowserRouter>}
          </SnackbarProvider>
        </ApiProvider>
      </SessionProvider>
    </QueryClientProvider>
  );
}
