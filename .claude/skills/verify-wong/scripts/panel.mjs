// Signs in to the wong dashboard with a token and captures each path given: a screenshot and an ARIA snapshot.
// Run it through `wong-trial panel`, which sets WONG_URL, WONG_TOKEN_FILE, EVIDENCE and NODE_PATH.
// PANEL_THEME=dark|light (default light) and PANEL_WIDTH (default 1280) change the capture.
import { createRequire } from "node:module";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const require = createRequire(join(process.env.NODE_PATH, "_"));
const { chromium } = require("playwright");

const url = process.env.WONG_URL;
const token = readFileSync(process.env.WONG_TOKEN_FILE, "utf8").trim();
const out = process.env.EVIDENCE;
const theme = process.env.PANEL_THEME || "light";
const width = Number(process.env.PANEL_WIDTH || 1280);
const paths = process.argv.slice(2).length ? process.argv.slice(2) : ["/", "/notes/projects/acme/stripe-retries.md", "/graph"];

const label = width === 1280 ? theme : `${theme}-${width}`;
const slug =(p) => (p === "/" ? "library" : p.replace(/^\/+/, "").replace(/[^a-zA-Z0-9]+/g, "-").replace(/-+$/, ""));
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme: theme });
const errors = [];
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => m.type() === "error" && errors.push(`console: ${m.text()}`));
let failed = false;

try {
  await page.goto(`${url}/login`);
  await page.screenshot({ path: join(out, `panel-${label}-0-login.png`) });
  await page.getByLabel("Token").fill(token);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForLoadState("networkidle");
  if (new URL(page.url()).pathname === "/login") throw new Error("sign-in failed: still on /login");
  console.log(`signed in: ${page.url()}`);

  for (const [i, p] of paths.entries()) {
    const res = await page.goto(url + p);
    await page.waitForLoadState("networkidle");
    const name = `panel-${label}-${i + 1}-${slug(p)}`;
    const h1 = (await page.locator("h1").first().textContent().catch(() => ""))?.trim();
    await page.screenshot({ path: join(out, `${name}.png`), fullPage: true });
    writeFileSync(join(out, `${name}.aria.txt`), `${page.url()}\n\n${await page.locator("body").ariaSnapshot()}\n`);
    console.log(`${p}: HTTP ${res.status()}, h1 "${h1}", ${name}.png`);
    if (res.status() >= 400) failed = true;
  }
} catch (e) {
  failed = true;
  console.log(`error: ${e.message}`);
  await page.screenshot({ path: join(out, `panel-${label}-error.png`), fullPage: true }).catch(() => {});
} finally {
  for (const e of errors) console.log(e);
  await browser.close();
}
process.exit(failed ? 1 : 0);
