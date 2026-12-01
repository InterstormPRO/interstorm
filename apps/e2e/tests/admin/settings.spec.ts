// spec: features/admin/settings.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	type APIResponse,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupGlobalRolesByPrefix,
	cleanupUsersByPrefix,
	createUserWithGlobalPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_SETTINGS_";
const RUN_ID = newRunId();
const SETTINGS_URL = `${BASE_URL}/admin/settings`;
const COLOR_PRESET_NAMES = [
	"Green",
	"Blue",
	"Teal",
	"Indigo",
	"Purple",
	"Pink",
	"Red",
	"Orange",
];

interface Branding {
	brand_name: string | null;
	primary_color_light: string | null;
	primary_color_dark: string | null;
}

// GET /branding is public and omits unset fields (omitempty), so normalise
// missing keys to null, which is also what PATCH /admin/settings takes to
// clear an override.
async function readBranding(request: APIRequestContext): Promise<Branding> {
	const response = await request.get(`${API_URL}/branding`);
	expect(response.ok()).toBeTruthy();
	const data = (await response.json()).data ?? {};
	return {
		brand_name: data.brand_name ?? null,
		primary_color_light: data.primary_color_light ?? null,
		primary_color_dark: data.primary_color_dark ?? null,
	};
}

async function writeBranding(request: APIRequestContext, branding: Branding) {
	await authRequest(request);
	const response = await request.patch(`${API_URL}/admin/settings`, {
		data: branding,
	});
	expect(response.ok()).toBeTruthy();
}

const brandNameField = (page: Page) =>
	page.getByRole("textbox", { name: "Brand Name" });
const saveButton = (page: Page) =>
	page.getByRole("button", { name: "Save changes" });
const colorPreset = (page: Page, name: string) =>
	page.getByRole("button", { name, exact: true });

async function openSettings(page: Page) {
	await signIn(page);
	await page.goto(SETTINGS_URL);
	await expect(
		page.getByRole("heading", { name: "Workspace Settings" }),
	).toBeVisible();
}

// ===========================================================================
// Rule: Access is gated by the settings.write permission
// ===========================================================================

test.describe("Settings page permission gating", () => {
	// Sign in fresh as the restricted user rather than reusing any stored session.
	test.use({ storageState: { cookies: [], origins: [] } });

	async function cleanup(request: APIRequestContext) {
		// Users must go first: a global role that still has members can't be deleted.
		await cleanupUsersByPrefix(request, PREFIX);
		await cleanupGlobalRolesByPrefix(request, PREFIX);
	}

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	async function createRestrictedUser(
		request: APIRequestContext,
		playwright: Parameters<typeof createUserWithGlobalPermissions>[1],
		label: string,
		permissions: Record<string, boolean>,
	): Promise<string> {
		const username = `${PREFIX}${label}_${RUN_ID}`;
		await createUserWithGlobalPermissions(request, playwright, {
			username,
			roleName: `${PREFIX}ROLE_${label}_${RUN_ID}`,
			// A role must grant something; projects.read is irrelevant to Settings
			// and lets the account reach the home page after signing in.
			permissions: { "projects:read": true, ...permissions },
		});
		return username;
	}

	test("A user without settings.write is redirected away from the Settings page", async ({
		page,
		request,
		playwright,
	}) => {
		const username = await createRestrictedUser(
			request,
			playwright,
			"NOSETTINGS",
			{},
		);

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(SETTINGS_URL);

		await expect(page).toHaveURL(/\/home/);
		await expect(page).not.toHaveURL(/\/admin\/settings/);
		await expect(
			page.getByRole("heading", { name: "Workspace Settings" }),
		).toHaveCount(0);
	});

	test("A user with only settings.write can open the Settings page", async ({
		page,
		request,
		playwright,
	}) => {
		const username = await createRestrictedUser(
			request,
			playwright,
			"SETTINGSWRITER",
			{ "settings:write": true },
		);

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(SETTINGS_URL);

		await expect(
			page.getByRole("heading", { name: "Workspace Settings" }),
		).toBeVisible();
		await expect(brandNameField(page)).toBeVisible();
	});
});

// ===========================================================================
// Rule: Branding form
// ===========================================================================

test.describe("Branding form", () => {
	let original: Branding;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		// Remember the instance's real branding, then start every test from a
		// known "nothing overridden" state.
		original = await readBranding(request);
		await writeBranding(request, {
			brand_name: null,
			primary_color_light: null,
			primary_color_dark: null,
		});
	});

	test.afterEach(async ({ request }) => {
		await writeBranding(request, original);
	});

	test("The Settings page shows the branding form with nothing selected", async ({
		page,
	}) => {
		await openSettings(page);

		await expect(brandNameField(page)).toHaveValue("");
		for (const name of COLOR_PRESET_NAMES) {
			await expect(colorPreset(page, name)).toHaveAttribute(
				"aria-pressed",
				"false",
			);
		}
		await expect(saveButton(page)).toBeDisabled();
	});

	test("Editing the brand name enables the Save button", async ({ page }) => {
		await openSettings(page);

		await brandNameField(page).fill(`${PREFIX}BRAND_${RUN_ID}`);

		await expect(saveButton(page)).toBeEnabled();
	});

	test("Restoring the stored brand name disables the Save button again", async ({
		page,
		request,
	}) => {
		const storedName = `${PREFIX}STORED_${RUN_ID}`;
		await writeBranding(request, {
			brand_name: storedName,
			primary_color_light: null,
			primary_color_dark: null,
		});
		await openSettings(page);
		await expect(brandNameField(page)).toHaveValue(storedName);
		await expect(saveButton(page)).toBeDisabled();

		await brandNameField(page).fill(`${storedName}_EDITED`);
		await expect(saveButton(page)).toBeEnabled();

		await brandNameField(page).fill(storedName);

		await expect(saveButton(page)).toBeDisabled();
	});

	test("Selecting a colour preset marks only that preset as selected", async ({
		page,
	}) => {
		await openSettings(page);

		await colorPreset(page, "Blue").click();

		await expect(colorPreset(page, "Blue")).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		for (const name of COLOR_PRESET_NAMES.filter((n) => n !== "Blue")) {
			await expect(colorPreset(page, name)).toHaveAttribute(
				"aria-pressed",
				"false",
			);
		}
		await expect(saveButton(page)).toBeEnabled();
	});

	test("Selecting another preset moves the selection", async ({ page }) => {
		await openSettings(page);
		await colorPreset(page, "Green").click();
		await expect(colorPreset(page, "Green")).toHaveAttribute(
			"aria-pressed",
			"true",
		);

		await colorPreset(page, "Red").click();

		await expect(colorPreset(page, "Red")).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		await expect(colorPreset(page, "Green")).toHaveAttribute(
			"aria-pressed",
			"false",
		);
	});

	test("Saving persists the brand name and colour and shows a confirmation", async ({
		page,
		request,
	}) => {
		const brandName = `${PREFIX}BRAND_${RUN_ID}`;
		await openSettings(page);
		await brandNameField(page).fill(brandName);
		await colorPreset(page, "Purple").click();

		const patch = page.waitForRequest(
			(req) =>
				req.method() === "PATCH" &&
				req.url().endsWith("/api/v1/admin/settings"),
		);
		await saveButton(page).click();

		const payload = (await patch).postDataJSON();
		expect(payload.brand_name).toBe(brandName);
		expect(payload.primary_color_light).toBe("#7c3aed");
		expect(payload.primary_color_dark).toBe("#a78bfa");

		await expect(
			page.getByText("Branding settings updated successfully"),
		).toBeVisible();
		await expect(saveButton(page)).toBeDisabled();

		const stored = await readBranding(request);
		expect(stored).toEqual({
			brand_name: brandName,
			primary_color_light: "#7c3aed",
			primary_color_dark: "#a78bfa",
		});
	});

	test("Saved branding is still shown after reloading the page", async ({
		page,
	}) => {
		const brandName = `${PREFIX}RELOAD_${RUN_ID}`;
		await openSettings(page);
		await brandNameField(page).fill(brandName);
		await colorPreset(page, "Teal").click();
		await saveButton(page).click();
		await expect(
			page.getByText("Branding settings updated successfully"),
		).toBeVisible();

		await page.reload();
		await expect(
			page.getByRole("heading", { name: "Workspace Settings" }),
		).toBeVisible();

		await expect(brandNameField(page)).toHaveValue(brandName);
		await expect(colorPreset(page, "Teal")).toHaveAttribute(
			"aria-pressed",
			"true",
		);
	});

	test("A failed save shows an error and keeps the form editable", async ({
		page,
	}) => {
		await openSettings(page);
		await page.route("**/api/v1/admin/settings", (route) =>
			route.request().method() === "PATCH"
				? route.fulfill({
						status: 500,
						contentType: "application/json",
						body: JSON.stringify({
							success: false,
							error: { code: "INTERNAL_ERROR", message: "boom" },
						}),
					})
				: route.continue(),
		);

		await brandNameField(page).fill(`${PREFIX}FAIL_${RUN_ID}`);
		await saveButton(page).click();

		await expect(
			page.getByText("Failed to save. Please try again."),
		).toBeVisible();
		await expect(
			page.getByText("Branding settings updated successfully"),
		).toHaveCount(0);
		await expect(saveButton(page)).toBeEnabled();
	});
});

// ===========================================================================
// Rule: Cost display modifiers
// ===========================================================================

const COST_SECTION_URL = `${SETTINGS_URL}?section=cost`;
const COST_API_URL = `${API_URL}/admin/settings/cost-display`;
// Readable by any authenticated member (the global list carries no per-caller
// permission gate), which is what makes it the cheapest place to check what a
// member is handed.
const GLOBAL_CONVERSATIONS_API_URL = `${API_URL}/agents/conversations?page_size=100`;

interface CostDisplay {
	cost_currency: string;
	cost_usd_factor: number;
	cost_rub_per_usd: number | null;
}

// Both ends are gated by settings.cost:write, so these run on the admin's
// session: the purchase rate is a company number and never public state.
async function readCostDisplay(
	request: APIRequestContext,
): Promise<CostDisplay> {
	await authRequest(request);
	const response = await request.get(COST_API_URL);
	expect(response.ok()).toBeTruthy();
	const data = (await response.json()).data ?? {};
	return {
		cost_currency: data.cost_currency ?? "USD",
		cost_usd_factor: data.cost_usd_factor ?? 1,
		cost_rub_per_usd: data.cost_rub_per_usd ?? null,
	};
}

async function writeCostDisplay(
	request: APIRequestContext,
	body: CostDisplay,
): Promise<APIResponse> {
	await authRequest(request);
	return request.put(COST_API_URL, { data: body });
}

const currencyButton = (page: Page, name: "Dollars" | "Rubles") =>
	page.getByRole("button", { name, exact: true });
const factorField = (page: Page) => page.getByLabel("Dollar coefficient");
const rateField = (page: Page) => page.getByLabel("Rubles per dollar");

async function openCostSection(page: Page) {
	await signIn(page);
	await page.goto(COST_SECTION_URL);
	await expect(
		page.getByRole("heading", { name: "Cost display" }),
	).toBeVisible();
}

test.describe("Cost display modifiers", () => {
	let original: CostDisplay;

	async function cleanupCostUsers(request: APIRequestContext) {
		// Users first: a global role that still has members cannot be deleted.
		await cleanupUsersByPrefix(request, PREFIX);
		await cleanupGlobalRolesByPrefix(request, PREFIX);
	}

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanupCostUsers(request);
		// Instance-wide money state, so remember it and start each test from the
		// untouched configuration: dollars, no markup, no rate.
		original = await readCostDisplay(request);
		const reset = await writeCostDisplay(request, {
			cost_currency: "USD",
			cost_usd_factor: 1,
			cost_rub_per_usd: null,
		});
		expect(reset.ok()).toBeTruthy();
	});

	test.afterEach(async ({ request }) => {
		await writeCostDisplay(request, original);
		await cleanupCostUsers(request);
	});

	test("The section shows the stored modifiers with nothing to save", async ({
		page,
	}) => {
		await openCostSection(page);

		await expect(currencyButton(page, "Dollars")).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		await expect(factorField(page)).toHaveValue("1");
		await expect(rateField(page)).toHaveValue("");
		await expect(saveButton(page)).toBeDisabled();
	});

	// Rubles with no rate is the one pair that would leave every member's amount
	// blank, so both the form and the API refuse it.
	test("Rubles without a rate are refused by the form and by the API", async ({
		page,
		request,
	}) => {
		await openCostSection(page);

		await currencyButton(page, "Rubles").click();

		await expect(
			page.getByText("Enter a rubles-per-dollar rate before choosing rubles."),
		).toBeVisible();
		await expect(saveButton(page)).toBeDisabled();

		const rejected = await writeCostDisplay(request, {
			cost_currency: "RUB",
			cost_usd_factor: 1,
			cost_rub_per_usd: null,
		});
		expect(rejected.status()).toBe(400);
		expect((await rejected.json()).error.message).toContain(
			"cost_rub_per_usd is required",
		);
		expect((await readCostDisplay(request)).cost_currency).toBe("USD");
	});

	test("An out-of-range coefficient is refused with its range", async ({
		page,
	}) => {
		await openCostSection(page);

		await factorField(page).fill("50");

		await expect(page.getByText(/between 0\.1 and 10/)).toBeVisible();
		await expect(saveButton(page)).toBeDisabled();
	});

	test("Saving a rate switches the display to rubles and survives a reload", async ({
		page,
		request,
	}) => {
		await openCostSection(page);
		await currencyButton(page, "Rubles").click();
		await rateField(page).fill("90");
		// The preview line is the admin's check that the number converts the way
		// they meant, so an entered rate has to move it off the em dash.
		await expect(page.getByText(/A dialog that cost/)).toBeVisible();

		const put = page.waitForRequest(
			(req) =>
				req.method() === "PUT" &&
				req.url().endsWith("/api/v1/admin/settings/cost-display"),
		);
		await saveButton(page).click();

		expect((await put).postDataJSON()).toEqual({
			cost_currency: "RUB",
			cost_usd_factor: 1,
			cost_rub_per_usd: 90,
		});
		await expect(
			page.getByText("Cost display updated successfully"),
		).toBeVisible();
		await expect(saveButton(page)).toBeDisabled();

		expect(await readCostDisplay(request)).toEqual({
			cost_currency: "RUB",
			cost_usd_factor: 1,
			cost_rub_per_usd: 90,
		});

		await page.reload();
		await expect(currencyButton(page, "Rubles")).toHaveAttribute(
			"aria-pressed",
			"true",
		);
		await expect(rateField(page)).toHaveValue("90");
	});

	// updated_by exists to be shown: a company number that changed without a name
	// attached has no audit trail.
	test("Saving reports who last changed the modifiers", async ({ page }) => {
		await openCostSection(page);

		await factorField(page).fill("1.2");
		await saveButton(page).click();

		await expect(
			page.getByText("Cost display updated successfully"),
		).toBeVisible();
		await expect(page.getByText(/^Updated /)).toBeVisible();
	});

	// What the modifier is for: a member reads the converted amount and never the
	// dollars the provider billed. The e2e stack has no working LLM credentials,
	// so most seeded conversations carry no cost at all — the loop over priced
	// items is then empty, while the two rules below it always hold.
	test("A member's dialog list carries rubles, never the raw dollars", async ({
		request,
		playwright,
	}) => {
		const saved = await writeCostDisplay(request, {
			cost_currency: "RUB",
			cost_usd_factor: 1,
			cost_rub_per_usd: 90,
		});
		expect(saved.ok()).toBeTruthy();

		const username = `${PREFIX}COSTMEMBER_${RUN_ID}`;
		await createUserWithGlobalPermissions(request, playwright, {
			username,
			roleName: `${PREFIX}ROLE_COST_${RUN_ID}`,
			// Deliberately no settings.cost:write — that action is what unlocks
			// cost_usd, so granting it here would test nothing.
			permissions: { "projects:read": true },
		});

		const memberApi = await playwright.request.newContext();
		try {
			const login = await memberApi.post(`${API_URL}/auth/login`, {
				data: { username, password: RESTRICTED_PASSWORD, rememberMe: false },
			});
			expect(login.ok()).toBeTruthy();

			const list = await memberApi.get(GLOBAL_CONVERSATIONS_API_URL);
			expect(list.ok()).toBeTruthy();
			const items = ((await list.json()).data?.items ?? []) as Array<
				Record<string, unknown>
			>;
			for (const item of items) {
				expect(item).not.toHaveProperty("cost_usd");
				if (item.cost_display != null) {
					expect(item.cost_currency).toBe("RUB");
				}
			}

			// The same endpoint for the cost admin keeps the source figure, and
			// the displayed amount is that figure at the saved rate.
			await authRequest(request);
			const adminList = await request.get(GLOBAL_CONVERSATIONS_API_URL);
			expect(adminList.ok()).toBeTruthy();
			const adminItems = ((await adminList.json()).data?.items ?? []) as Array<
				Record<string, unknown>
			>;
			for (const item of adminItems) {
				if (typeof item.cost_usd !== "number") continue;
				expect(item.cost_currency).toBe("RUB");
				expect(item.cost_display).toBeCloseTo(
					(item.cost_usd as number) * 90,
					2,
				);
			}
		} finally {
			await memberApi.dispose();
		}
	});
});
