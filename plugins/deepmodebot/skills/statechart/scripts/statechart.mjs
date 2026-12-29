#!/usr/bin/env node
// Node excludes installed dependencies from its automatic type stripping.
if (import.meta.url.includes("/node_modules/")) {
  const loader = new URL("./load-driver.mjs", import.meta.url).href;
  await import(loader);
  // The driver forwards execArgv to both its worker and its cleanup process.
  process.execArgv.push("--import", loader);
}
await import("./statechart.ts");
