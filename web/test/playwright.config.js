import { defineConfig } from "@playwright/test";

export default defineConfig({
  workers: 2,
  fullyParallel: true, // lets CI split the tests evenly
  reporter: "dot",
  expect: { timeout: 15000 }, // Firefox on a busy CI machine can need over 5 seconds to start the engine
  use: { screenshot: "only-on-failure" },
  projects: [
    ...["chromium", "firefox", "webkit"].map(browserName => ({ name: browserName, use: { browserName } })),
    { name: "phone", use: { browserName: "chromium", viewport: { width: 320, height: 640 }, isMobile: true, hasTouch: true } },
  ],
});
