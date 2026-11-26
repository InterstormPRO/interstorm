import { chromium } from "playwright";

const BASE = process.env.E2E_BASE_URL ?? "http://localhost";
const USER = process.env.E2E_USERNAME ?? "admin";
const PASS = process.env.E2E_PASSWORD ?? "e2e-admin-password";

const browser = await chromium.launch();
const page = await (await browser.newContext({ locale: "en-US" })).newPage();

await page.goto(`${BASE}/`);
await page.getByRole("textbox", { name: "Username" }).fill(USER);
await page.getByRole("textbox", { name: "Password" }).fill(PASS);
await page.getByRole("button", { name: "Sign in" }).click();
await page.waitForTimeout(2500);

await page.goto(`${BASE}/conversations`);
await page.waitForTimeout(3500);

const buttons = await page.evaluate(() =>
	Array.from(document.querySelectorAll("button"))
		.map((b) => ({
			text: (b.innerText || "").trim().slice(0, 40),
			pressed: b.getAttribute("aria-pressed"),
			title: b.getAttribute("title"),
			disabled: b.disabled,
		}))
		.filter((b) => b.text || b.title),
);
console.log("=== composer buttons");
console.log(JSON.stringify(buttons, null, 2));

await page.screenshot({ path: "/work/.tmp-composer.png" });
await browser.close();
