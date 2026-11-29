import * as esbuild from "esbuild";
import { execFileSync } from "node:child_process";
import path from "node:path";
const here = path.dirname(new URL(import.meta.url).pathname);
const APP = process.env.APP_DIR ?? path.resolve(here, "../..");
const OUT = process.env.OUT_DIR ?? path.join(here, "out");
await esbuild.build({
  entryPoints: [path.join(here, "entry.tsx")],
  bundle: true,
  platform: "node",
  format: "cjs",
  outfile: path.join(here, "out.cjs"),
  jsx: "automatic",
  nodePaths: [path.join(APP, "node_modules")],
  alias: { APP: APP },
  define: { APP_DIR: JSON.stringify(APP), OUT_DIR: JSON.stringify(OUT), __DEV__: "false", "process.env.NODE_ENV": '"production"' },
  logLevel: "warning",
  plugins: [{
    name: "shims",
    setup(b) {
      b.onResolve({ filter: /^@shopify\/react-native-skia$/ }, () => ({ path: path.join(here, "skia-shim.ts") }));
      b.onResolve({ filter: /^react-native$/ }, () => ({ path: path.join(here, "rn-stub.js") }));
    },
  }],
});
execFileSync("mkdir", ["-p", OUT]);
execFileSync("node", [path.join(here, "out.cjs"), ...process.argv.slice(2)], { stdio: "inherit" });
