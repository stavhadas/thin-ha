import { mount } from 'svelte';
import App from './App.svelte';
import './settings/settings.css';
import { t } from './i18n';

document.title = t('app.name');

const target = document.getElementById('app');
if (!target) throw new Error('#app missing from index.html');

if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  // Registers only in a secure context (localhost or HTTPS, FR-64 in M4).
  navigator.serviceWorker.register('/sw.js').catch(() => undefined);
}

export default mount(App, { target });
