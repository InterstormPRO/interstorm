/**
 * Office file rendering for the chat fast path.
 *
 * The fast path has no filesystem and no code execution, so a document,
 * spreadsheet or deck is rendered here in-process and the bytes are uploaded
 * as a conversation attachment. Escalating to the sandbox is still the way to
 * verify or refine a file: the same tools stay available there.
 */
export * from "./blocks.js";
export * from "./csv.js";
export * from "./docx.js";
export * from "./names.js";
export * from "./pdf.js";
export * from "./pptx.js";
export * from "./sheets.js";
export * from "./xlsx.js";
