// The cores Playwright starts (playwright.config.ts).
export const port = 18080;
// A second core runs the pairing-demo scenario for the add-device flow.
export const pairingPort = 18081;
export const pairingURL = `http://127.0.0.1:${String(pairingPort)}`;
