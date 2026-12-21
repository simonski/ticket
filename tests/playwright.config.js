const { defineConfig } = require('@playwright/test');

module.exports = defineConfig({
  testDir: './playwright',
  workers: 1,
  timeout: 30000,
  use: { browserName: 'chromium' },
});
