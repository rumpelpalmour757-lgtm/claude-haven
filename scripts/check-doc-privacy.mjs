import { lstatSync, readFileSync } from "node:fs";
import { isMainModule } from "./is-main-module.mjs";

// These are complete, pre-existing examples, not a list of trusted usernames.
const examples = new Map([
  ["docs/linux.md", ["/home/alice/Projects/demo"]],
  ["docs/windows.md", ["C:/Users/姓名/Projects/demo", "/c/Users/姓名/Projects/demo"]],
  ["docs/troubleshooting.md", ["C:/Users/Jae Young"]],
]);
const home = /(?:[A-Z]:\/Users\/|(?:^|[^\w.-])\/(?:[a-z]\/)?(?:Users|home)\/)[\p{L}\p{N}_.@+-]/iu;

export function privateLines(file, text) {
  const findings = [];
  for (const [index, raw] of text.split(/\r?\n/).entries()) {
    let line = raw.replace(/%2f|%5c/gi, "/").replace(/%3a/gi, ":").replace(/\\+/g, "/");
    if (file === "deploy/cloud/README.md") {
      line = line.replaceAll("--user cage --workdir /home/cage ", "");
    }
    for (const sample of examples.get(file) ?? []) {
      // Only suppress the exact inline code span, never a longer path.
      line = line.replaceAll("\x60" + sample + "\x60", "");
    }
    if (home.test(line)) findings.push(file + ":" + (index + 1));
  }
  return findings;
}

export function checkDocPrivacy(files) {
  const findings = [];
  for (const file of files) {
    if (!/\.(?:mdx?|rst|adoc|txt)$/i.test(file) || !lstatSync(file).isFile()) continue;
    findings.push(...privateLines(file, readFileSync(file, "utf8")));
  }
  return findings;
}

// Also usable in a source snapshot without Git metadata. Read document
// contents from stdin so a finding cannot put the actual path in a log.
if (isMainModule(import.meta.url)) {
  const file = process.argv[2];
  if (!file || /^(?:[a-z]:|[/\\])|[\r\n]/i.test(file)) {
    console.error("Usage: node scripts/check-doc-privacy.mjs relative-document-name < document");
    process.exit(2);
  }
  const findings = privateLines(file, readFileSync(0, "utf8"));
  if (findings.length) {
    console.error(findings.join("\n"));
    process.exitCode = 1;
  }
}
