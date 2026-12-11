import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { BrowserRouter, MemoryRouter, Route, Routes } from 'react-router-dom';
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
import { ModelsPage } from './pages/ModelsPage';
import { NewProgramPage } from './pages/NewProgramPage';
import { PreviewPage } from './pages/PreviewPage';
import { ProgramsPage } from './pages/ProgramsPage';
import { ResultsPage } from './pages/ResultsPage';
import { RunPage } from './pages/RunPage';
import { TokensPage } from './pages/TokensPage';
import { UploadPage } from './pages/UploadPage';

export interface AppProps {
  config: AppConfig;
  initialToken?: string | null;
  initialPath?: string;
  deps?: PkceDeps;
}

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/" element={<HomePage />} />
        <Route path="/datasets" element={<DatasetsPage />} />
        <Route path="/datasets/new" element={<UploadPage />} />
        <Route path="/datasets/:id" element={<DatasetPage />} />
        <Route path="/programs" element={<ProgramsPage />} />
        <Route path="/programs/new" element={<NewProgramPage />} />
        <Route path="/programs/:id/preview" element={<PreviewPage />} />
        <Route path="/programs/:id/actions" element={<ActionsPage />} />
        <Route path="/programs/:id/results" element={<ResultsPage />} />
        <Route path="/runs/:id" element={<RunPage />} />
        <Route path="/models" element={<ModelsPage />} />
        <Route path="/apps" element={<AppsPage />} />
        <Route path="/apps/:id" element={<AppPage />} />
        <Route path="/tokens" element={<TokensPage />} />
        <Route path="*" element={<HomePage />} />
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
          {initialPath ? <MemoryRouter initialEntries={[initialPath]}>{routes}</MemoryRouter> : <BrowserRouter>{routes}</BrowserRouter>}
        </ApiProvider>
      </SessionProvider>
    </QueryClientProvider>
  );
}
