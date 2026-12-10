import { createRoot } from 'react-dom/client';
import './styles/tokens.css';
import './styles/app.css';
import { App } from './App';
import { loadConfig, type AppConfig } from './config';

async function loadAppConfig(): Promise<AppConfig> {
  if (import.meta.env.MODE === 'demo') {
    const { startDemo } = await import('./demo/browser');
    return startDemo();
  }
  return loadConfig();
}

async function startApp() {
  const config = await loadAppConfig();
  createRoot(document.getElementById('root') as HTMLElement).render(<App config={config} />);
}

void startApp();
