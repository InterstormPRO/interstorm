import type { DocautoField } from "@/lib/docauto-api";

/**
 * The editor keeps rows under a local key so React state follows them while
 * they move; the payload never sees it.
 */
export type FieldDraft = DocautoField & { rowKey: string };

/** Why a field row cannot be sent yet. */
export type FieldRowProblem = "missing" | "invalid";

/**
 * A key becomes a placeholder token in the template, so the server takes 1-64
 * characters with no whitespace and no braces — braces are what a placeholder
 * is made of. Kept in sync with fieldKeyRE in the docauto service.
 */
const FIELD_KEY_RE = /^[^\s{}]{1,64}$/;

export function fieldKeyProblem(key: string): FieldRowProblem | null {
	const trimmed = key.trim();
	if (trimmed === "") return "missing";
	return FIELD_KEY_RE.test(trimmed) ? null : "invalid";
}

/**
 * A row whose text inputs are all still empty is the editor's own scaffolding:
 * a new draft starts with one so the author sees what a field looks like.
 * Sending it would fail the whole form over a key nobody meant to write.
 */
export function isFieldRowBlank(row: DocautoField): boolean {
	const values = [
		row.key,
		row.label,
		row.mask,
		row.search,
		row.hint,
		row.placeholder,
		row.path,
	];
	return values.every((value) => (value ?? "").trim() === "");
}

/** What to tell the author about a row: nothing for untouched scaffolding. */
export function fieldRowProblem(row: DocautoField): FieldRowProblem | null {
	return isFieldRowBlank(row) ? null : fieldKeyProblem(row.key);
}

/**
 * A row the server can take as a field. This is not the same question as
 * fieldRowProblem: an untouched scaffold row has nothing to report and still is
 * not a field, and a half-filled row is a field the author has to finish.
 */
export function isKeyedField(row: DocautoField): boolean {
	return fieldKeyProblem(row.key) === null;
}

/** The rows the server can accept — blanks dropped, text trimmed. */
export function fieldPayload(rows: FieldDraft[]): DocautoField[] {
	return rows
		.filter((row) => !isFieldRowBlank(row))
		.map(({ rowKey: _rowKey, ...field }) => ({
			...field,
			key: field.key.trim(),
			label: field.label?.trim() || undefined,
			mask: field.mask?.trim() || undefined,
			search: field.search?.trim() || undefined,
			hint: field.hint?.trim() || undefined,
		}));
}

/**
 * What the editor may send, and what it may freeze into a version.
 *
 * Saving needs a name and the document the form will fill — not a finished field
 * list. The list is what the markup pass reads out of that document, so demanding
 * a key before the document could be opened meant inventing one without ever
 * seeing which blocks the template offers. Completeness is a property of the
 * published version, and the docauto service refuses an empty one the same way.
 */
export function formReadiness(input: {
	name: string;
	needsTemplate: boolean;
	hasTemplate: boolean;
	rowProblems: (FieldRowProblem | null)[];
	orphanRule: boolean;
	keyedFields: number;
}): { canSave: boolean; canPublish: boolean } {
	const shapeIsSound =
		input.name.trim() !== "" &&
		input.rowProblems.every((problem) => problem === null) &&
		!input.orphanRule &&
		(!input.needsTemplate || input.hasTemplate);
	return {
		canSave: shapeIsSound,
		canPublish: shapeIsSound && input.keyedFields > 0,
	};
}
