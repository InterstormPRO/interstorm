/**
 * File-name and colour helpers shared by the Office tools.
 *
 * The model writes a human file name ("Квартальный отчёт"), not a path: the
 * attachment endpoint stores the bytes under that name and the web client
 * shows it on the file card, so the name has to survive Windows, macOS and
 * the API's own storage keys.
 */

const EXTENSION_PATTERN = /\.[A-Za-z0-9]{1,5}$/;
const RESERVED_WINDOWS_NAMES = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\..*)?$/i;

/**
 * Turns whatever the model produced into a safe base name with the extension
 * of the format actually rendered. Returns null when nothing usable is left,
 * so the caller can fall back to a timestamped default.
 */
export function safeBaseName(raw: string | undefined): string | null {
	if (!raw) return null;
	const withoutPath = stripControlChars(raw)
		.replace(/\\/g, "/")
		.split("/")
		.pop()
		?.replace(/[<>:"|?*]/g, "-")
		.replace(/\s+/g, " ")
		.trim();
	if (!withoutPath) return null;
	const withoutExtension = withoutPath.replace(EXTENSION_PATTERN, "").trim();
	if (!withoutExtension || RESERVED_WINDOWS_NAMES.test(withoutExtension)) {
		return null;
	}
	// 120 characters keeps room for the extension inside the 255-byte limit
	// most filesystems apply, even for Cyrillic (two bytes per character in
	// UTF-8 is the worst case for the scripts we expect).
	return withoutExtension.slice(0, 120);
}

/** Drops C0 controls and DEL: a newline in a name breaks the multipart
 * header it ends up in. */
function stripControlChars(value: string): string {
	let cleaned = "";
	for (const character of value) {
		const code = character.codePointAt(0) ?? 0;
		if (code >= 0x20 && code !== 0x7f) cleaned += character;
	}
	return cleaned;
}

/** Base name plus the canonical extension for the format. */
export function officeFileName(
	raw: string | undefined,
	extension: string,
): string {
	const base = safeBaseName(raw) ?? defaultBaseName();
	return `${base}.${extension}`;
}

function defaultBaseName(): string {
	const now = new Date();
	const pad = (value: number) => String(value).padStart(2, "0");
	return [
		"document",
		`${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}`,
		`${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`,
	].join("-");
}

/**
 * Normalises an accent colour for pptxgenjs / exceljs, which expect six hex
 * digits without a leading "#". An unusable value is dropped instead of
 * failing the whole call: colour is cosmetic, the file is not.
 */
export function normaliseHexColor(raw: string | undefined): string | undefined {
	if (!raw) return undefined;
	const hex = raw.trim().replace(/^#/, "");
	return /^[0-9a-fA-F]{6}$/.test(hex) ? hex.toUpperCase() : undefined;
}
