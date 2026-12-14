import { expect, test } from "@playwright/test";
import {
	BASE_URL,
	authRequest,
	createProject,
	createProjectAgent,
	newRunId,
	signIn,
	uploadSkillPackage,
} from "../helpers/e2e-api";

test("debug catalog dom", async ({ page, request }) => {
	await authRequest(request);
	const run = newRunId();
	const skillName = `e2e-dbg-${run.toLowerCase()}`;
	const projectId = await createProject(request, `E2E_DBG_${run}`);
	const agent = await createProjectAgent(request, projectId, `E2E_DBG_BOT_${run}`);
	await uploadSkillPackage(request, [
		{
			path: "SKILL.md",
			content: `---\nname: ${skillName}\ndescription: debug\nversion: 1.0.0\n---\n\n# dbg\n`,
		},
		{ path: "scripts/build.py", content: "print(1)\n" },
	]);

	await signIn(page);
	await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
	await page.getByRole("tab", { name: "Skills" }).click();
	await expect(page.getByText("Skill catalog", { exact: true })).toBeVisible();

	const info = await page.evaluate((name) => {
		const headings = Array.from(document.querySelectorAll("p")).filter(
			(p) => (p.textContent ?? "").trim() === "Skill catalog",
		);
		const chains = headings.map((p) => {
			const chain: string[] = [];
			let cur: HTMLElement | null = p;
			for (let i = 0; i < 5 && cur; i += 1) {
				chain.push(`${cur.tagName}.${cur.className}`);
				cur = cur.parentElement;
			}
			return chain;
		});
		const rows = Array.from(document.querySelectorAll("div.rounded-lg")).map(
			(d) => `${(d as HTMLElement).className} :: ${(d.textContent ?? "").slice(0, 70)}`,
		);
		const hits = Array.from(document.querySelectorAll("*")).filter(
			(el) => (el.textContent ?? "").includes(name) && el.children.length === 0,
		);
		return {
			headings: headings.length,
			chains,
			rows,
			leafHits: hits.map((el) => {
				const chain: string[] = [];
				let cur: HTMLElement | null = el as HTMLElement;
				for (let i = 0; i < 6 && cur; i += 1) {
					chain.push(`${cur.tagName}.${cur.className}`);
					cur = cur.parentElement;
				}
				return chain;
			}),
		};
	}, skillName);

	console.log(JSON.stringify(info, null, 2));
});
