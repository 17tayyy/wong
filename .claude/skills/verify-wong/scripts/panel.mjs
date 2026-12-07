// Signs in to the wong dashboard with a token and captures each path given: a screenshot and an ARIA snapshot.
// Run it through `wong-trial panel`, which sets WONG_URL, WONG_TOKEN_FILE, EVIDENCE, PANEL_RUN and NODE_PATH.
// PANEL_THEME=dark|light (default light), PANEL_WIDTH (default 1280) and PANEL_TAG (before, after…) change the capture.
// PANEL_EDIT=<note path> with PANEL_APPEND=<line> edits that note in the dashboard's editor before the captures.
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
const edit = process.env.PANEL_EDIT || "";
const append = process.env.PANEL_APPEND || "";
const paths = process.argv.slice(2).length ? process.argv.slice(2) : ["/", "/notes/projects/acme/stripe-retries.md", "/graph"];

const label = [process.env.PANEL_RUN, process.env.PANEL_TAG, theme, width === 1280 ? "" : String(width)].filter(Boolean).join("-");
const slug = (p) => (p === "/" ? "library" : p.replace(/^\/+/, "").replace(/[^a-zA-Z0-9]+/g, "-").replace(/-+$/, ""));
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme: theme });
const errors = [];
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => m.type() === "error" && errors.push(`console: ${m.text()}`));
let failed = false;

async function capture(name) {
  await page.screenshot({ path: join(out, `panel-${label}-${name}.png`), fullPage: true });
  writeFileSync(join(out, `panel-${label}-${name}.aria.txt`), `${page.url()}\n\n${await page.locator("body").ariaSnapshot()}\n`);
}

try {
  await page.goto(`${url}/login`);
  await page.screenshot({ path: join(out, `panel-${label}-0-login.png`) });
  await page.getByLabel("Token").fill(token);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForLoadState("networkidle");
  if (new URL(page.url()).pathname === "/login") throw new Error("sign-in failed: still on /login");
  console.log(`signed in: ${page.url()}`);

  if (edit) {
    if (!append) throw new Error("PANEL_EDIT goes with PANEL_APPEND, the line to add to the note");
    await page.goto(`${url}/notes/${edit}`);
    await page.getByRole("navigation", { name: "View" }).getByRole("link", { name: "Markdown" }).click();
    await page.waitForLoadState("networkidle");
    const file = page.getByRole("textbox", { name: "The note file, frontmatter and body" });
    await capture(`edit-1-${slug(edit)}`);
    await file.fill(`${(await file.inputValue()).trimEnd()}\n\n${append}\n`);
    await file.press("Control+s");
    await page.getByRole("banner").getByRole("status").filter({ hasText: /^(Saved|Not saved)$/ }).waitFor();
    await capture(`edit-2-${slug(edit)}-saved`);
    console.log(`edit ${edit}: status "${await page.getByRole("banner").getByRole("status").textContent()}"`);
    await page.getByRole("navigation", { name: "View" }).getByRole("link", { name: "Page" }).click();
    await page.waitForLoadState("networkidle");
    await capture(`edit-3-${slug(edit)}-page`);
    const saved = (await page.locator("body").textContent()).includes(append);
    console.log(`edit ${edit}: now at ${new URL(page.url()).pathname}, the new line is ${saved ? "shown" : "NOT shown"}`);
    if (!saved) failed = true;
  }

  for (const [i, p] of paths.entries()) {
    const res = await page.goto(url + p);
    await page.waitForLoadState("networkidle");
    const name = `${i + 1}-${slug(p)}`;
    const h1 = (await page.locator("h1").first().textContent().catch(() => ""))?.trim();
    await capture(name);
    console.log(`${p}: HTTP ${res.status()}, h1 "${h1}", panel-${label}-${name}.png`);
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
