import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    globals: true,
    // styles.css is read as raw text by tokens-contrast.test.ts; by default Vitest blanks CSS.
    css: { include: [/styles\.css/] },
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
  },
});
