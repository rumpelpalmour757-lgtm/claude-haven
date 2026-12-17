"""python scripts/bench-chromium.py <baseline-sha> [chromium-binary] (needs Playwright)."""
import json
from pathlib import Path
import re
import subprocess
import sys
from playwright.sync_api import sync_playwright

if len(sys.argv) not in (2, 3) or not re.fullmatch("[0-9a-f]{7,40}", sys.argv[1]):
    raise SystemExit(__doc__)
root = Path(__file__).resolve().parents[1]
module = "ui/src/workspace-state.mjs"
origin = "http://localhost:15971/"
files = {
    origin + "old": subprocess.check_output(["git", "show", sys.argv[1] + ":" + module], cwd=root),
    origin + "new": (root / module).read_bytes(),
    origin + "bench": (root / "scripts/bench-workspace.mjs").read_bytes(),
}


def serve(route):
    url = route.request.url
    if url in files:
        return route.fulfill(content_type="text/javascript", body=files[url])
    if url != origin:
        return route.abort()
    return route.fulfill(content_type="text/html", body="<title>Benchmark</title>",
                         headers={"Cross-Origin-Opener-Policy": "same-origin",
                                  "Cross-Origin-Embedder-Policy": "require-corp"})


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=sys.argv[2] if len(sys.argv) == 3 else None)
    print("Chromium", browser.version, file=sys.stderr)
    page = browser.new_page()
    page.route("**/*", serve)
    page.goto(origin)
    for size in (16, 128, 512, 1024, 2048):
        results = page.evaluate("""async n => {
          const {benchmark} = await import('/bench');
          return benchmark(n, [await import('/old'), await import('/new')], localStorage);
        }""", size)
        for result in results:
            print(json.dumps(result), flush=True)
    browser.close()
