import { defineConfig } from '@playwright/test';

// PW_CHROMIUM_PATH: a Chromium binary to use when Playwright cannot download one for this OS (for example Ubuntu 20.04).
export default defineConfig({
	use: process.env.PW_CHROMIUM_PATH ? { launchOptions: { executablePath: process.env.PW_CHROMIUM_PATH } } : {},
	webServer: { command: 'npm run build && npm run preview', port: 4173 },
	testMatch: '**/*.e2e.{ts,js}'
});
