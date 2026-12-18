// The cores Playwright starts (playwright.config.ts). E2E_PORT moves them, so
// several runs (one per --project, say) can go side by side.
export const port = Number(process.env.E2E_PORT ?? 18080);
// A second core runs the pairing-demo scenario for the add-device flow.
export const pairingPort = port + 1;
export const pairingURL = `http://127.0.0.1:${String(pairingPort)}`;
// A third core runs home-50: every device class, for the controls and Settings.
export const homePort = port + 2;
export const homeURL = `http://127.0.0.1:${String(homePort)}`;

// THIN_HA_BIN overrides the binary path.
export const bin = process.env.THIN_HA_BIN ?? '../bin/thin-ha';
export const baseURL = `http://127.0.0.1:${String(port)}`;

// The admin the setup creates on every core.
export const admin = { username: 'ana', display_name: 'Ana', password: 'correct horse' };
