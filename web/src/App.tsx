import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { BrowserRouter, MemoryRouter, Navigate, Route, Routes, useParams } from 'react-router-dom';
import { ApiProvider } from './api/context';
import { SessionProvider } from './auth/session';
import type { PkceDeps } from './auth/pkce';
import { Layout } from './components/Layout';
import type { AppConfig } from './config';
import { ActionsPage } from './pages/ActionsPage';
import { AppPage } from './pages/AppPage';
import { AppsPage } from './pages/AppsPage';
import { DatasetPage } from './pages/DatasetPage';
import { DatasetsPage } from './pages/DatasetsPage';
import { HomePage } from './pages/HomePage';
import { NewProgramPage } from './pages/NewProgramPage';
import { PreviewPage } from './pages/PreviewPage';
import { ProgramsPage } from './pages/ProgramsPage';
import { ResultsPage } from './pages/ResultsPage';
import { RunPage } from './pages/RunPage';
import { SettingsPage } from './pages/SettingsPage';
import { SnackbarProvider } from './ui/Snackbar';
import { UploadPage } from './pages/UploadPage';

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

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/" element={<HomePage />} />
        <Route path="/data" element={<DatasetsPage />} />
        <Route path="/data/new" element={<UploadPage />} />
        <Route path="/data/:id" element={<DatasetPage />} />
        <Route path="/programs" element={<ProgramsPage />} />
        <Route path="/programs/new" element={<NewProgramPage />} />
        <Route path="/programs/:id" element={<ResultsPage />} />
        <Route path="/programs/:id/preview" element={<PreviewPage />} />
        <Route path="/programs/:id/actions" element={<ActionsPage />} />
        <Route path="/programs/:id/results" element={<Redirect to={(id) => `/programs/${id}`} />} />
        <Route path="/runs/:id" element={<RunPage />} />
        <Route path="/apps" element={<AppsPage />} />
        <Route path="/apps/:id" element={<AppPage />} />
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="/settings/:section" element={<SettingsPage />} />
        <Route path="/datasets" element={<Navigate to="/data" replace />} />
        <Route path="/datasets/new" element={<Navigate to="/data/new" replace />} />
        <Route path="/datasets/:id" element={<Redirect to={(id) => `/data/${id}`} />} />
        <Route path="/models" element={<Navigate to="/settings/models" replace />} />
        <Route path="/tokens" element={<Navigate to="/settings/agents" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  );
}

export function App({ config, initialToken, initialPath, deps }: AppProps) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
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
