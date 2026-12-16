// Test harness for r3-hist-d.test.mjs (round-3 historical issue checks).
//
// Builds the real UI components with Vite in SSR mode into a temporary
// directory and renders them with react-dom/server. Nothing is written inside
// the repository: the entry module is virtual, and the Vite cache and output
// live under the system temporary directory.

import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
export const uiRoot = join(here, "..");
export const srcDir = here;

const entryID = "virtual:r3-hist-d-entry";
const resolvedEntry = "\0" + entryID;
// ui/.generated is produced by `npm run prepare-ui` and is not in git. The
// components under test only reference these modules from event handlers and
// effects, which server rendering does not run, so small stubs stand in.
const generatedStubs = {
  "xterm.mjs": "export class Terminal {}",
  "novnc/core/rfb.js": "export default class RFB {}",
  "novnc/core/input/util.js": "export const getKeycode = () => \"\"; export const getKeysym = () => 0;",
};
const stubPrefix = "\0r3-hist-d-generated:";

const entrySource = `
export { renderToStaticMarkup } from "react-dom/server";
export { createElement } from "react";
export { setClientContext } from "${srcDir}/client-context.mjs";
export { AccountGate, AccountSettings, __r3hdAccountContext } from "${srcDir}/account.jsx";
export { __r3hdSettingsPage } from "${srcDir}/host-plugins.jsx";
export { DesktopList } from "${srcDir}/account-desktops.jsx";
export { desktopAccess, fallbackDesktopInstance } from "${srcDir}/account-desktop-state.mjs";
`;

// Exposes two module-private components to the test without editing them.
const exportPrivate = {
  "account.jsx": "\nexport { AccountContext as __r3hdAccountContext };\n",
  "host-plugins.jsx": "\nexport { SettingsPage as __r3hdSettingsPage };\n",
};

// Server rendering needs a server snapshot for useSyncExternalStore; the
// interface language store only passes the client one. The test bundle adds
// the same function as the server snapshot. The build fails if the call
// changes, so the shim never silently stops matching.
const serverSnapshot = {
  file: "interface-language.mjs",
  from: "useSyncExternalStore(subscribe, () => state)",
  to: "useSyncExternalStore(subscribe, () => state, () => state)",
};

let loaded;

export function loadUI() {
  loaded ??= build();
  return loaded;
}

async function build() {
  const vite = await import(pathToFileURL(join(uiRoot, "node_modules/vite/dist/node/index.js")).href);
  const work = mkdtempSync(join(tmpdir(), "r3-hist-d-ui-"));
  const outDir = join(work, "out");
  globalThis.window ??= globalThis;
  try {
    await vite.build({
      root: uiRoot,
      configFile: false,
      logLevel: "silent",
      cacheDir: join(work, "cache"),
      publicDir: false,
      define: { "import.meta.productSources": "[]" },
      plugins: [{
        name: "r3-hist-d",
        enforce: "pre",
        resolveId(id) {
          // Vite may hand the entry over already joined to the root.
          if (id === entryID || id.endsWith("/" + entryID)) return resolvedEntry;
          const generated = id.match(/\.generated\/(.+)$/);
          if (generated) {
            if (!(generated[1] in generatedStubs)) throw new Error(`r3-hist-d: no stub for .generated/${generated[1]}`);
            return stubPrefix + generated[1];
          }
          return null;
        },
        load(id) {
          if (id === resolvedEntry) return entrySource;
          if (id.startsWith(stubPrefix)) return generatedStubs[id.slice(stubPrefix.length)];
          return null;
        },
        transform(code, id) {
          const file = id.split("?")[0];
          if (file === join(srcDir, serverSnapshot.file)) {
            if (code.split(serverSnapshot.from).length !== 2) throw new Error(`r3-hist-d: ${serverSnapshot.file} changed; update the harness`);
            return { code: code.replace(serverSnapshot.from, serverSnapshot.to), map: null };
          }
          for (const [name, tail] of Object.entries(exportPrivate)) {
            if (file === join(srcDir, name)) return { code: code + tail, map: null };
          }
          return null;
        },
      }],
      build: {
        ssr: entryID,
        outDir,
        emptyOutDir: true,
        write: true,
        minify: false,
        rolldownOptions: { output: { codeSplitting: false, entryFileNames: "entry.mjs" } },
      },
      ssr: { noExternal: true },
    });
    return await import(pathToFileURL(join(outDir, "entry.mjs")).href);
  } finally {
    process.once("exit", () => rmSync(work, { recursive: true, force: true }));
  }
}

// Renders `element` inside AccountContext with the given value.
export function renderWithAccount(ui, value, element) {
  const { createElement: h, renderToStaticMarkup, __r3hdAccountContext: AccountContext } = ui;
  return renderToStaticMarkup(h(AccountContext.Provider, { value }, element));
}

export function accountContextValue(account, extra = {}) {
  const noop = () => {};
  const reject = async () => { throw new Error("r3-hist-d: unexpected call"); };
  return {
    account,
    error: "",
    logoutNotice: "",
    refresh: reject,
    act: reject,
    deviceSupport: null,
    deviceAction: reject,
    deviceNotice: "",
    setDeviceNotice: noop,
    recovery: null,
    missedRecovery: null,
    dismissRecovery: noop,
    recheckDevices: noop,
    ...extra,
  };
}

// Returns the source of the arrow function passed as `prop={...}` in a JSX file.
export async function extractJSXHandler(file, prop) {
  const acorn = await import("acorn");
  const { default: jsx } = await import("acorn-jsx");
  const source = readFileSync(file, "utf8");
  const parser = acorn.Parser.extend(jsx());
  const ast = parser.parse(source, { ecmaVersion: "latest", sourceType: "module" });
  const found = [];
  const visit = (node) => {
    if (!node || typeof node.type !== "string") return;
    if (node.type === "JSXAttribute" && node.name?.name === prop && node.value?.type === "JSXExpressionContainer") {
      found.push(node.value.expression);
    }
    for (const key of Object.keys(node)) {
      const child = node[key];
      if (Array.isArray(child)) child.forEach(visit);
      else if (child && typeof child === "object" && typeof child.type === "string") visit(child);
    }
  };
  visit(ast);
  if (found.length !== 1) throw new Error(`expected one ${prop} handler in ${file}, found ${found.length}`);
  const [expression] = found;
  const line = source.slice(0, expression.start).split("\n").length;
  return { code: source.slice(expression.start, expression.end), line };
}

// Evaluates a handler with every free identifier taken from `scope`; any
// identifier missing from `scope` becomes a recorder, so a fix that reports
// through a function this harness does not know about is still observed.
export function bindHandler(code, scope, calls) {
  const recorder = (name) => (...args) => { calls.push({ name, args }); };
  const sandbox = new Proxy(scope, {
    has: (target, key) => typeof key === "string" && !(key in globalThis && !(key in target)),
    get: (target, key) => {
      if (key === Symbol.unscopables) return undefined;
      if (key in target) return target[key];
      return recorder(String(key));
    },
  });
  return new Function("sandbox", `with (sandbox) { return (${code}); }`)(sandbox);
}
