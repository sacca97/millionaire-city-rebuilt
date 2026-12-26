import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

// Only the tests use this; tools/build bundles the client.
export default defineConfig({
  resolve: { alias: { "@mcity/rules": fileURLToPath(new URL("../../packages/rules/src/index.ts", import.meta.url)) } }
});
