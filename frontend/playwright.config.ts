import { defineConfig } from '@playwright/test';

// PW_CHROMIUM_PATH: a Chromium binary to use when Playwright cannot download one for this OS (for example Ubuntu 20.04).
export default defineConfig({
	// One worker and one retry: parallel Chromium instances plus a build exhaust memory on small hosts, and the kernel then SIGKILLs a browser at random.
	workers: 1,
	retries: 1,
	use: process.env.PW_CHROMIUM_PATH ? { launchOptions: { executablePath: process.env.PW_CHROMIUM_PATH } } : {},
	webServer: { command: 'npm run build && npm run preview', port: 4173 },
	testMatch: '**/*.e2e.{ts,js}'
});
