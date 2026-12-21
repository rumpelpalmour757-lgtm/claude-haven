// Offline, synthetic entries in a fresh browser profile. No host or account checks.
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const { chromium } = createRequire(import.meta.url)(process.env.CAGE_PLAYWRIGHT_MODULE || "playwright-core");
const browser = await chromium.launch({ executablePath: process.env.CAGE_TEST_BROWSER_PATH });
try {
  const page = await browser.newPage({ offline: true });
  page.setDefaultTimeout(5000);
  const sheet = new URL("./ACCEPTANCE.html", import.meta.url);
  const verdict = page.locator("#verdict");
  const choice = (name, value) => page.locator(`input[name="${name}"][value="${value}"]`);
  const newSheet = async (platform, kind) => {
    await page.goto(sheet.href);
    await choice("platform", platform).check();
    await choice("kind", kind).check();
    assert.equal(await page.locator("#todo").textContent(), "33");
  };
  const warning = async () => {
    assert.match(await verdict.innerText(), /异常.*暂停.*撤回/);
    assert.equal(await page.locator('.options input[value="pass"]:enabled').count(), 0);
  };

  for (const platform of ["win", "mac"]) {
    await newSheet(platform, "live");
    const cells = await page.locator(".phase select").all();
    assert.equal(cells.length, 6);
    for (const cell of cells) await cell.selectOption("paired");
    assert.match(await verdict.innerText(), /不代表实测通过/);

    const issues = await page.locator('.options input[value="issue"]').all();
    assert.equal(issues.length, 33);
    for (const input of issues) {
      await input.check();
      await warning();
      await choice(await input.getAttribute("name"), "todo").check();
      assert.equal(await page.locator("#issue").textContent(), "0");
      assert.doesNotMatch(await verdict.innerText(), /暂停/);
    }
    await choice("origin", "pass").check();
    await choice("dns", "issue").check();
    await warning();
    assert.equal(await page.locator("#issue").textContent(), "1");
    assert.equal(await page.locator("#pass").textContent(), "1");
    assert.ok(await choice("origin", "pass").isChecked());

    await page.emulateMedia({ media: "print" });
    await page.evaluate(() => window.dispatchEvent(new Event("beforeprint")));
    await warning();
    assert.ok(await verdict.isVisible());
    for (const input of [choice("origin", "pass"), choice("dns", "issue")]) {
      const mark = await input.evaluate(el => getComputedStyle(el.nextElementSibling, "::before").content);
      assert.match(mark, /■/);
    }
    await page.emulateMedia({ media: "screen" });

    await choice("owner_vpn", "issue").check();
    await choice("dns", "unknown").check();
    await warning();
    await choice("owner_vpn", "unknown").check();
    assert.ok(await choice("dns", "pass").isEnabled());
    assert.equal(await page.locator("#unknown").textContent(), "2");
    assert.doesNotMatch(await verdict.innerText(), /暂停/);

    await cells[3].selectOption("issue");
    await warning();
    assert.equal(await cells[4].inputValue(), "none");
    assert.ok(await cells[4].isDisabled());
    assert.ok(await choice("origin", "pass").isChecked());
  }

  await newSheet("win", "trial");
  await choice("dns", "issue").check();
  assert.match(await verdict.innerText(), /演练.*不得交付/);
  assert.ok(await choice("origin", "pass").isDisabled());
  console.log("PASS: checklist warnings, protected observations, printed marks and trial mode");
} finally {
  await browser.close();
}
