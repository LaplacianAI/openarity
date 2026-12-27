import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// base is "/ui/" and not "/": the SPA is mounted under a prefix so it cannot
// swallow /teams, /users or /auth, and asset URLs have to agree with that or
// the page loads and every script 404s.
//
// The build stays in this directory. Getting it into the brain binary is the
// Makefile's job, not this file's — a Vite config that knows where a Go
// package lives breaks the day somebody moves one.
const brain = process.env.DASHBOARD_BRAIN || "http://127.0.0.1:21120";

export default defineConfig({
  plugins: [
    // Before the React plugin, which is what the router plugin's own docs
    // require: it generates routeTree.gen.ts from src/routes and React has to
    // transform the result rather than the other way round.
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    react(),
    tailwindcss(),
  ],
  resolve: {
    alias: { "@": new URL("./src", import.meta.url).pathname },
  },
  base: "/ui/",
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  server: {
    // `npm run dev` serves the SPA on its own port and proxies the API to a
    // brain, so the dev loop keeps hot reload without the page being
    // cross-origin from what it calls. The brain on this machine unless
    // DASHBOARD_BRAIN names another, such as a staging one whose data a
    // screen is judged against; changeOrigin lets an HTTPS brain behind a
    // proxy route the request by its own host name.
    proxy: Object.fromEntries(
      ["/auth", "/me", "/teams", "/users", "/whoami"].map((path) => [
        path,
        { target: brain, changeOrigin: true },
      ]),
    ),
  },
  test: {
    // jsdom rather than the default node environment: these are components,
    // and a component test without a DOM asserts nothing useful.
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    // A form test types into several fields; under coverage on a busy
    // machine that outlasts the default five seconds.
    testTimeout: 20_000,
    css: false,
    coverage: {
      provider: "v8",
      reporter: ["text-summary"],
      include: ["src/**/*.{ts,tsx}"],
      // Entry points, generated route trees and vendored shadcn components.
      exclude: [
        "src/main.tsx",
        "src/test/**",
        "src/components/ui/**",
        "src/routeTree.gen.ts",
        "src/**/*.d.ts",
      ],
      // A few points under what main measured (lines 78%, branches 70%,
      // functions 66%), so a change that ships untested code fails CI.
      // Raise these as coverage grows; never lower them to make a change pass.
      thresholds: {
        lines: 75,
        statements: 75,
        branches: 65,
        functions: 60,
      },
    },
  },
});
