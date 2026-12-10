import { createRoot } from 'react-dom/client';
import { App } from './App';
import { loadConfig } from './config';

async function startApp() {
  const config = await loadConfig();
  createRoot(document.getElementById('root') as HTMLElement).render(<App config={config} />);
}

void startApp();
