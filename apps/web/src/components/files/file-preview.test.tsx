import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FilePreviewDialog } from "@/components/files/file-preview";

// The dialog is the one place both conversation artifacts and task attachments
// are shown, so its two non-obvious paths are pinned here: an Office document
// goes through the API's PDF rendering (?preview=pdf) and a browser-renderable
// file through the inline form (?preview=1).

const CONTENT_URL = "/api/v1/projects/p/conversations/c/attachments/a/content";

const OFFICE = {
	fileName: "report.docx",
	contentType:
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	url: CONTENT_URL,
};

function renderDialog(file: Parameters<typeof FilePreviewDialog>[0]["file"]) {
	return render(<FilePreviewDialog file={file} onClose={() => {}} />);
}

describe("FilePreviewDialog", () => {
	beforeEach(() => {
		Object.defineProperty(URL, "createObjectURL", {
			configurable: true,
			writable: true,
			value: vi.fn(() => "blob:preview-1"),
		});
		Object.defineProperty(URL, "revokeObjectURL", {
			configurable: true,
			writable: true,
			value: vi.fn(),
		});
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("renders an Office document through the API's PDF conversion", async () => {
		const fetchMock = vi.fn(async () => ({
			ok: true,
			status: 200,
			blob: async () => new Blob(["%PDF-1.7"], { type: "application/pdf" }),
		}));
		vi.stubGlobal("fetch", fetchMock);

		renderDialog(OFFICE);

		const frame = await screen.findByTitle(OFFICE.fileName);
		expect(frame.tagName).toBe("IFRAME");
		expect(frame).toHaveAttribute("src", "blob:preview-1");
		// A blob: URL carries the app's origin, so the frame itself is locked.
		expect(frame).toHaveAttribute("sandbox", "");
		expect(fetchMock).toHaveBeenCalledWith(`${CONTENT_URL}?preview=pdf`, {
			credentials: "same-origin",
		});
	});

	it("explains a document it cannot render and still offers the download", async () => {
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => ({ ok: false, status: 503 })),
		);

		renderDialog(OFFICE);

		expect(
			await screen.findByText(/can't be previewed here/i),
		).toBeInTheDocument();
		expect(screen.getByRole("link", { name: /download/i })).toHaveAttribute(
			"href",
			`${CONTENT_URL}?download=1`,
		);
	});

	it("asks for the inline form of a browser-renderable file", () => {
		renderDialog({
			...OFFICE,
			fileName: "scan.pdf",
			contentType: "application/pdf",
		});

		expect(screen.getByTitle("scan.pdf")).toHaveAttribute(
			"src",
			`${CONTENT_URL}?preview=1`,
		);
	});

	it("says so when the type has no preview at all", () => {
		renderDialog({
			...OFFICE,
			fileName: "bundle.zip",
			contentType: "application/zip",
		});

		expect(screen.getByText(/can't be previewed here/i)).toBeInTheDocument();
	});
});
