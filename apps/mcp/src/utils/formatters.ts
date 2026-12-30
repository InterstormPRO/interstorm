import { ZodError } from "zod";
import type {
	Attachment,
	CustomFieldDefinition,
	Document,
	Meeting,
	Project,
	ProjectMember,
	Site,
	SiteForm,
	SiteFormDestinationOption,
	SiteFormField,
	SiteImage,
	SitePage,
	Sprint,
	Task,
	TaskActivity,
	TaskLink,
	TaskStatus,
	TaskType,
} from "../types/index.js";
import { blocknoteToMarkdown } from "./converters.js";

/**
 * Formats a thrown error for the calling agent. A raw ZodError's .message is
 * a JSON dump of every issue — for an array of N invalid items that's N
 * near-identical blocks (e.g. 8 nodes missing posX/posY renders as 16+
 * repeated issues), which buries the one actionable fact under noise. This
 * collapses issues that differ only by array index into a single deduped
 * line with a count, so the caller sees e.g. "nodes.set.*.posX: Required
 * (x8)" instead of the same message eight times over.
 */
export function formatToolError(error: unknown): string {
	if (error instanceof ZodError) {
		const counts = new Map<string, number>();
		for (const issue of error.issues) {
			const path = issue.path
				.map((segment) => (typeof segment === "number" ? "*" : segment))
				.join(".");
			const key = path ? `${path}: ${issue.message}` : issue.message;
			counts.set(key, (counts.get(key) ?? 0) + 1);
		}
		const lines = [...counts.entries()].map(([key, count]) =>
			count > 1 ? `${key} (x${count})` : key,
		);
		return `Invalid arguments:\n${lines.join("\n")}`;
	}
	return error instanceof Error ? error.message : "Unknown error";
}

/**
 * Turns a non-ok API response into an error message for the calling agent.
 * The backend's error envelope is JSON ({ error, error_code, ... }); when the
 * body parses as that shape, this surfaces its `error` message directly —
 * prefixed with "Permission denied" for 403s — instead of dumping the raw
 * status/body, so a permission failure reads as an actionable instruction
 * ("you don't have permission to do that") rather than looking like a server
 * malfunction the agent might retry. Falls back to the raw status/body when
 * the response isn't that JSON shape (e.g. a proxy error page).
 */
export function formatApiRequestError(
	status: number,
	statusText: string,
	errorText: string,
): string {
	let apiMessage: string | undefined;
	try {
		const parsed = JSON.parse(errorText);
		if (
			parsed &&
			typeof parsed === "object" &&
			typeof parsed.error === "string"
		) {
			apiMessage = parsed.error;
		}
	} catch {
		// Not the JSON error envelope — fall through to the raw-text format below.
	}

	if (apiMessage) {
		return status === 403
			? `Permission denied: ${apiMessage}`
			: `${apiMessage} (HTTP ${status})`;
	}

	return `API request failed: ${status} ${statusText} - ${errorText}`;
}

/**
 * Formats a task object into a readable string.
 * @param task - The task object to format
 * @returns Formatted task string with description in Markdown
 */
export function formatTask(task: Task): string {
	const description = task.description
		? blocknoteToMarkdown(task.description)
		: "No description";

	return `Task #${task.task_number}: ${task.title}
ID: ${task.id}
Status: ${task.status_id || "None"}
Type: ${task.task_type_id || "None"}
Sprint: ${task.sprint_id || "None"}
Assignees: ${task.assignee_ids && task.assignee_ids.length > 0 ? task.assignee_ids.join(", ") : "Unassigned"}
Parent Task: ${task.parent_task_id || "None"}
Importance: ${task.importance}
Story Points: ${task.story_points ?? "None"}
Tags: ${task.tags && task.tags.length > 0 ? task.tags.join(", ") : "None"}
Start Date: ${task.start_date || "None"}
Due Date: ${task.due_date || "None"}
Created: ${task.created_at}
Updated: ${task.updated_at}

Description:
${description}`;
}

/**
 * Formats a comprehensive task detail view with all related information.
 * @param task - The task object
 * @param project - The project object
 * @param status - The task status object (if available)
 * @param taskType - The task type object (if available)
 * @param sprint - The sprint object (if available)
 * @param assignees - The assignee member objects (if available)
 * @param reporter - The reporter member object (if available)
 * @param parentTask - The parent task object (if available)
 * @param subtasks - Array of subtasks (if available)
 * @param attachments - Array of attachments (if available)
 * @param activities - Array of activities (if available)
 * @param customFields - Array of custom field definitions (if available)
 * @returns Comprehensive formatted task detail string
 */
const DISPLAY_LINK_LABELS: Record<string, string> = {
	blocks: "Blocks",
	is_blocked_by: "Is blocked by",
	relates_to: "Relates to",
	duplicates: "Duplicates",
	is_duplicated_by: "Is duplicated by",
};

export function formatTaskDetail(
	task: Task,
	project?: Project,
	status?: TaskStatus,
	taskType?: TaskType,
	sprint?: Sprint,
	assignees?: ProjectMember[],
	reporter?: ProjectMember,
	parentTask?: Task,
	subtasks?: Task[],
	attachments?: Attachment[],
	activities?: TaskActivity[],
	customFields?: CustomFieldDefinition[],
	links?: TaskLink[],
): string {
	const description = task.description
		? blocknoteToMarkdown(task.description)
		: "No description";

	const taskIdPrefix = project?.task_id_prefix || "";

	const sections: string[] = [];

	sections.push(
		`# Task ${taskIdPrefix ? `${taskIdPrefix}-` : ""}${task.task_number}: ${task.title}`,
	);

	sections.push(`**ID:** ${task.id}`);

	if (status || task.status_id) {
		sections.push(
			`**Status:** ${status ? status.name : task.status_id || "None"}${status?.color ? ` (Color: ${status.color})` : ""}`,
		);
	}

	if (taskType || task.task_type_id) {
		sections.push(
			`**Type:** ${taskType ? taskType.name : task.task_type_id || "None"}${taskType?.icon ? ` (Icon: ${taskType.icon})` : ""}${taskType?.color ? ` (Color: ${taskType.color})` : ""}`,
		);
	}

	if (sprint || task.sprint_id) {
		sections.push(
			`**Sprint:** ${sprint ? sprint.name : task.sprint_id || "None"}`,
		);
	}

	if (
		(assignees && assignees.length > 0) ||
		(task.assignee_ids && task.assignee_ids.length > 0)
	) {
		const label =
			assignees && assignees.length > 0
				? assignees
						.map((a) => `${a.full_name || a.username} (@${a.username})`)
						.join(", ")
				: (task.assignee_ids ?? []).join(", ") || "Unassigned";
		sections.push(`**Assignees:** ${label}`);
	}

	if (reporter || task.reporter_id) {
		sections.push(
			`**Reporter:** ${reporter ? `${reporter.full_name || reporter.username} (@${reporter.username})` : task.reporter_id || "None"}`,
		);
	}

	if (parentTask || task.parent_task_id) {
		sections.push(
			`**Parent Task:** ${parentTask ? `${parentTask.title} (#${parentTask.task_number})` : task.parent_task_id || "None"}`,
		);
	}

	sections.push(`**Importance:** ${task.importance}`);
	sections.push(`**Story Points:** ${task.story_points ?? "None"}`);

	if (task.tags && task.tags.length > 0) {
		sections.push(`**Tags:** ${task.tags.join(", ")}`);
	} else {
		sections.push(`**Tags:** None`);
	}

	if (task.start_date) {
		sections.push(`**Start Date:** ${task.start_date}`);
	}

	if (task.due_date) {
		sections.push(`**Due Date:** ${task.due_date}`);
	}

	sections.push(`**Created:** ${task.created_at}`);
	sections.push(`**Updated:** ${task.updated_at}`);

	sections.push("");

	if (customFields && customFields.length > 0) {
		sections.push("## Custom Fields");
		for (const field of customFields) {
			const value = task.custom_fields?.[field.field_key];
			sections.push(
				`- **${field.display_name}** (${field.field_type}): ${formatCustomFieldValue(value, field.field_type)}`,
			);
		}
		sections.push("");
	}

	sections.push("## Description");
	sections.push(description);

	if (subtasks && subtasks.length > 0) {
		sections.push("");
		sections.push("## Subtasks");
		subtasks.forEach((subtask, index) => {
			sections.push(
				`${index + 1}. **${subtask.title}** (#${subtask.task_number}) - Status ID: ${subtask.status_id || "None"}, Type ID: ${subtask.task_type_id || "None"}, Assignee IDs: ${subtask.assignee_ids && subtask.assignee_ids.length > 0 ? subtask.assignee_ids.join(", ") : "Unassigned"}`,
			);
		});
	}

	if (attachments && attachments.length > 0) {
		sections.push("");
		sections.push("## Attachments");
		attachments.forEach((attachment) => {
			sections.push(
				`- **${attachment.file.file_name}** (${formatFileSize(attachment.file.file_size)}) - ID: ${attachment.id}, Uploaded: ${attachment.created_at}`,
			);
		});
	}

	if (links && links.length > 0) {
		sections.push("");
		sections.push("## Linked Tasks");
		links.forEach((link) => {
			const label =
				DISPLAY_LINK_LABELS[link.display_link_type] || link.display_link_type;
			const t = link.linked_task;
			const taskRef = t ? `#${t.task_number} — ${t.title} (ID: ${t.id})` : "";
			sections.push(`- **${label}:** ${taskRef} *(Link ID: ${link.id})*`);
		});
	}

	if (activities && activities.length > 0) {
		sections.push("");
		sections.push("## Activities");
		activities.forEach((activity) => {
			sections.push(
				`- **${activity.activity_type}** by ${activity.actor_name} (@${activity.actor_username}) - ${activity.created_at}`,
			);
			if (activity.activity_type === "comment" && activity.content) {
				const commentContent = blocknoteToMarkdown(activity.content as any);
				if (commentContent && commentContent.trim() !== "") {
					const indentedCommentContent = commentContent
						.split("\n")
						.map((line, index) => (index === 0 ? `  - ${line}` : `    ${line}`))
						.join("\n");
					sections.push(indentedCommentContent);
				}
			}
		});
	}

	return sections.join("\n");
}

function formatCustomFieldValue(value: unknown, fieldType: string): string {
	if (value === null || value === undefined) {
		return "None";
	}

	switch (fieldType) {
		case "boolean":
			return String(value);
		case "multi_select":
			if (Array.isArray(value)) {
				return value.join(", ");
			}
			return String(value);
		default:
			return String(value);
	}
}

export function formatFileSize(bytes: number): string {
	if (bytes === 0) return "0 Bytes";
	const k = 1024;
	const sizes = ["Bytes", "KB", "MB", "GB"];
	const i = Math.floor(Math.log(bytes) / Math.log(k));
	return `${Math.round((bytes / k ** i) * 100) / 100} ${sizes[i]}`;
}

/**
 * Formats a document object into a readable string.
 * @param doc - The document object to format
 * @returns Formatted document string with content in Markdown
 */
export function formatDocument(doc: Document): string {
	const content = doc.content ? blocknoteToMarkdown(doc.content) : "No content";

	return `Document: ${doc.title}
ID: ${doc.id}
Project: ${doc.project_id || "None"}
Folder: ${doc.folder_id || "None"}
Position: ${doc.position}
Created by: ${doc.created_by || "Unknown"}
Updated by: ${doc.updated_by || "Unknown"}
Created: ${doc.created_at}
Updated: ${doc.updated_at}

Content:
${content}`;
}

/**
 * Formats a project object into a readable string.
 * @param project - The project object to format
 * @returns Formatted project string
 */
export function formatProject(project: Project): string {
	return `Project: ${project.name}
ID: ${project.id}
Description: ${project.description || "No description"}
Task ID Prefix: ${project.task_id_prefix || "None"}
Created by: ${project.created_by || "Unknown"}
Created: ${project.created_at}`;
}

/**
 * The site's identity on one line: the brand colors that were chosen, the
 * typography slots, the theme switch and the favicon. A color the owner never
 * chose is left out — an empty hex would read as a real value, while the truth
 * is that the starter's own palette is still in play.
 * @param site - The site object to describe
 * @returns One-line identity summary
 */
function formatSiteBrand(site: Site): string {
	const b = site.branding ?? {};
	const chosen: string[] = [];
	if (b.background) chosen.push(`background ${b.background}`);
	if (b.surface) chosen.push(`surface ${b.surface}`);
	if (b.text) chosen.push(`text ${b.text}`);
	if (b.brand) chosen.push(`brand ${b.brand}`);
	if (b.brand_secondary) chosen.push(`brand2 ${b.brand_secondary}`);

	const fonts = b.fonts;
	const slots: string[] = [];
	if (fonts?.body) slots.push(`body ${fonts.body}`);
	if (fonts?.headings) slots.push(`headings ${fonts.headings}`);
	if (fonts?.mono) slots.push(`mono ${fonts.mono}`);
	if (fonts?.families?.length) {
		slots.push(
			`${fonts.families.length} collected (${fonts.families.map((f) => f.name).join(", ")})`,
		);
	}

	return [
		chosen.length
			? chosen.join(", ")
			: "no colors chosen (the starter's own palette)",
		`fonts: ${slots.join(", ") || "not set"}`,
		`theme switch: ${site.themes_enabled ? "on" : "off"}`,
		`favicon: ${site.favicon_url || "none"}`,
	].join(" | ");
}

// The kit is derived state — no row stores it — so this view can only say where
// the chrome lives and how an agent proves it is there.
const SITE_KIT_NOTE =
	"src/paca-kit (shared SiteLayout, SiteHead, SiteHeader, SiteFooter, Button, " +
	"LeadForm): derived state, so get_site cannot say whether it is installed " +
	"— call apply_site_kit, which is idempotent and answers installed/files/forms";

/**
 * Formats a site object into a readable string.
 * @param site - The site object to format
 * @returns Formatted site string
 */
export function formatSite(site: Site): string {
	return `Site: ${site.name}
ID: ${site.id}
Slug: ${site.slug}
Starter: ${site.starter}
Status: ${site.status}
Hosting: ${site.hosting_mode || "interstorm"}
Served at: ${site.public_url || "no address yet"}
Domain: ${site.domain || "None"}
Languages: ${site.locales?.length ? `${site.locales.join(", ")} (default: ${site.default_locale || "unset"})` : "single language"}
Brand: ${formatSiteBrand(site)}
Site kit: ${SITE_KIT_NOTE}
Repository: ${site.repository_id || "None"}
Environment: ${site.environment_id || "Pending"}
Auto-deploy: ${site.auto_deploy ? "on" : "off"}
Created: ${site.created_at}${site.error_message ? `\nError: ${site.error_message}` : ""}`;
}

/**
 * Formats one row of the site list: everything needed to pick a site out of
 * several and address it with the other site tools.
 * @param site - The site object to format
 * @returns One-line site summary
 */
export function formatSiteListItem(site: Site): string {
	const parts = [
		`${site.name}`,
		`id: ${site.id}`,
		`slug: ${site.slug}`,
		`status: ${site.status}`,
		`starter: ${site.starter}`,
	];
	if (site.public_url) parts.push(`served at: ${site.public_url}`);
	if (site.hosting_mode) parts.push(`hosting: ${site.hosting_mode}`);
	if (site.locales?.length) {
		parts.push(`languages: ${site.locales.join(", ")}`);
	}
	parts.push(
		`repository: ${site.repository_id || "none"}`,
		`environment: ${site.environment_id || "pending"}`,
	);
	if (site.status === "error" && site.error_message) {
		parts.push(`error: ${site.error_message}`);
	}
	return `- ${parts.join(" · ")}`;
}

/**
 * Formats a site library image into a readable string.
 * @param image - The site image object to format
 * @returns Formatted image string
 */
export function formatSiteImage(image: SiteImage): string {
	return `Image: ${image.name}
URL: ${image.url}
Size: ${image.size} bytes
Alt: ${image.alt || "Not set"}`;
}

// The site's primary form's slug: the row a site is created with and the one
// the legacy /leads routes are served from, so it is called out in a list
// where the others are not.
const SITE_FORM_PRIMARY_SLUG = "main";

/**
 * One field of a named form as a line an agent can act on: the payload key it
 * carries (`{{event.<key>}}` downstream), its label, type and whether it is
 * required. Options are spelled out because a select's choices are the only
 * values the field can ever carry.
 * @param field - The form's field
 * @returns One-line field summary
 */
function formatSiteFormField(field: SiteFormField): string {
	const parts = [
		`${field.key} (${field.label})`,
		`type: ${field.type}`,
		field.required ? "required" : "optional",
	];
	if (field.placeholder) parts.push(`placeholder: ${field.placeholder}`);
	if (field.options?.length)
		parts.push(`options: ${field.options.join(" | ")}`);
	return `  - ${parts.join(", ")}`;
}

/**
 * Formats one named lead form into what an agent decides with: the slug a
 * page renders it under, the fields it collects, and where its submissions go.
 *
 * The webhook token is deliberately absent — the client strips it on the way
 * in — so this view cannot leak the credential. What it says instead is
 * whether an intake exists yet (`has_token`), which is the fact that decides
 * whether a destination write is still owed.
 * @param form - The form to format
 * @returns Multi-line form summary
 */
export function formatSiteForm(form: SiteForm): string {
	const fields = form.fields?.length
		? form.fields.map(formatSiteFormField).join("\n")
		: "  - (no fields: the form posts whatever the page sends)";
	const destination =
		form.destination_kind === "automation"
			? form.automation_id
				? `automation ${form.automation_id}${form.node_id ? ` (webhook node ${form.node_id})` : " (no webhook node yet)"}`
				: "no automation chosen yet"
			: form.destination_kind === "lead_task"
				? `lead task${form.lead_project_id ? ` in project ${form.lead_project_id}` : " in the site's own project"}${form.lead_tags?.length ? `, tagged ${form.lead_tags.join(", ")}` : ""}${form.lead_assignee_id ? `, assigned to ${form.lead_assignee_id}` : ""}${form.lead_task_type_id ? `, type ${form.lead_task_type_id}` : ""}${form.lead_due_days != null ? (form.lead_due_days === 0 ? ", due on arrival day" : `, due in ${form.lead_due_days} day(s)`) : ""}${form.lead_notify_emails?.length ? `, e-mail to ${form.lead_notify_emails.join(", ")}` : ""}`
				: "no destination yet";
	return [
		`Form: ${form.name}`,
		`ID: ${form.id}`,
		`Slug: ${form.slug}`,
		`Fields:`,
		fields,
		`Submit label: ${form.submit_label || "(component default)"}`,
		`Success text: ${form.success_text || "(component default)"}`,
		`Destination: ${destination}`,
		`Intake: ${form.has_token ? "provisioned" : "not provisioned yet — call set_site_form_destination"}`,
		`Posted to: ${form.webhook_path || "nothing yet"}`,
	].join("\n");
}

/**
 * Formats a site's whole form set: the slugs the pages can render, which one
 * is the primary, and whether any of them still lacks a destination. The list
 * is the answer to "can I put a form on this page" — a slug absent here has
 * nothing behind it, so `<LeadForm form="…">` would render nothing.
 * @param forms - The site's forms, primary first
 * @returns One block of form lines
 */
export function formatSiteFormList(forms: SiteForm[]): string {
	const lines = forms.map((form) => {
		const parts = [
			`${form.slug}`,
			`"${form.name}"`,
			`id: ${form.id}`,
			`fields: ${form.fields?.length ?? 0}`,
			`destination: ${form.destination_kind === "automation" ? (form.automation_id ? "automation" : "none yet") : form.destination_kind === "lead_task" ? "lead task" : "none yet"}`,
		];
		if (form.slug === SITE_FORM_PRIMARY_SLUG)
			parts.push("primary (what /leads serves)");
		return `- ${parts.join(" · ")}`;
	});
	const missing = forms.filter((form) => !form.has_token);
	const tail = missing.length
		? `\n\n${missing.length} of them have no intake yet: call set_site_form_destination for each (lead_task or automation).`
		: '\n\nEvery form has its intake: a page renders one with <LeadForm form="slug" /> and a button opens it with <Button form="slug" />.';
	return `${lines.join("\n")}${tail}`;
}

/**
 * Formats the page inventory: one line per route — what answers there, which
 * file or collection entry it comes from, and whether the studio can edit it
 * inline. An agent links only to routes listed here, so the count and the routes
 * are the actionable part; a template page's words are content (edit them with
 * write_site_entry), a custom page's are code (edit the file).
 * @param pages - The site's inventoried pages
 * @returns One block of page lines
 */
export function formatSitePageList(pages: SitePage[]): string {
	return pages
		.map((page) => {
			const parts = [
				page.route,
				page.title || "(no title)",
				`kind: ${page.kind}`,
				page.entry ? `entry: pages/${page.entry}` : `file: ${page.file}`,
			];
			if (page.in_menu) parts.push("in menu");
			if (page.locale) parts.push(`locale: ${page.locale}`);
			if (page.description) parts.push(`"${page.description}"`);
			return `- ${parts.join(" · ")}`;
		})
		.join("\n");
}

/**
 * Formats the destination picker's candidates: the project's automations and
 * the webhook nodes each one already exposes, so a form can be pointed at an
 * existing entry point instead of getting a new one.
 * @param options - The project's automations as the destination endpoint lists them
 * @returns One block of automation lines
 */
export function formatSiteFormDestinations(
	options: SiteFormDestinationOption[],
): string {
	const lines = options.map((option) => {
		const nodes = option.webhook_nodes?.length
			? option.webhook_nodes.map((node) => node.node_id).join(", ")
			: "none (a destination write creates one)";
		return `- ${option.name} · id: ${option.automation_id} · status: ${option.status} · webhook nodes: ${nodes}`;
	});
	return lines.join("\n");
}

/**
 * Formats a sprint object into a readable string.
 * @param sprint - The sprint object to format
 * @returns Formatted sprint string
 */
export function formatSprint(sprint: Sprint): string {
	return `Sprint: ${sprint.name}
ID: ${sprint.id}
Project: ${sprint.project_id}
Start Date: ${sprint.start_date || "None"}
End Date: ${sprint.end_date || "None"}
Goal: ${sprint.goal || "None"}
Status: ${sprint.status}
Created: ${sprint.created_at}
Updated: ${sprint.updated_at}`;
}

/**
 * Formats a meeting into a readable string.
 *
 * The transcription and protocol states are part of the answer rather than
 * detail to look up: an agent that booked a meeting needs to know whether there
 * will be anything to read out of it afterwards.
 * @param meeting - The meeting object to format
 * @returns Formatted meeting string
 */
export function formatMeeting(meeting: Meeting): string {
	return `Meeting: ${meeting.title}
ID: ${meeting.id}
Project: ${meeting.project_id}
Scheduled: ${meeting.scheduled_at}
Duration: ${meeting.duration_minutes} minutes
Status: ${meeting.status}
Room: ${meeting.room_name}
Task: ${meeting.source_task_id || "None"}
Recording: ${meeting.recording_status}
Transcript: ${meeting.transcription_status}
Protocol: ${meeting.protocol_generation_status}
Created: ${meeting.created_at}
Updated: ${meeting.updated_at}${meeting.description ? `\n\nDescription:\n${meeting.description}` : ""}`;
}

/**
 * Formats a list of items with a separator.
 * @param items - Array of items to format
 * @param formatter - Function to format each item
 * @param separator - Separator string between items
 * @returns Formatted string with all items
 */
export function formatList<T>(
	items: T[],
	formatter: (item: T) => string,
	separator: string = "\n\n---\n\n",
): string {
	return items.map(formatter).join(separator);
}
