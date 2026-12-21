import path from "node:path";

/** Whether `rel`, a path.relative() result, stays inside its base: it is
 *  not absolute and does not climb out through a ".." segment. A name that
 *  only starts with two dots ("..notes.md") is inside. */
export function isInsideRelative(rel: string): boolean {
	return (
		!path.isAbsolute(rel) && rel !== ".." && !rel.startsWith(`..${path.sep}`)
	);
}
