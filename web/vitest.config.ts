import { mergeConfig } from "vite";
import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vitest/config";
import vite from "./vite.config.ts";
const editorPackages = ["react-codemirror", "codemirror-theme-okaidia", "codemirror-themes", "codemirror-extensions-classname", "codemirror-extensions-basic-setup"];
export default mergeConfig(vite, defineConfig({
  // UIW publishes both CJS and ESM. Resolve its browser entrypoints consistently,
  // as Vite does in production, to retain CodeMirror's extension class identities.
  resolve: { alias: Object.fromEntries(editorPackages.map((name) => [
    `@uiw/${name}`, fileURLToPath(new URL(`./node_modules/@uiw/${name}/esm/index.js`, import.meta.url)),
  ])) },
  test: {
  environment: "jsdom", globals: true, setupFiles: ["./src/compat/test-setup.ts"], restoreMocks: true, css: false,
  server: { deps: { inline: [/@uiw\//, /@codemirror\//, /^codemirror$/, /@lezer\//] } },
} }));
