import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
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
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("renders an Office document through the API's PDF conversion", async () => {
		const cancel = vi.fn(async () => {});
		const fetchMock = vi.fn(async () => ({
			ok: true,
			status: 200,
			body: { cancel },
		}));
		vi.stubGlobal("fetch", fetchMock);

		renderDialog(OFFICE);

		const frame = await screen.findByTitle(OFFICE.fileName);
		expect(frame.tagName).toBe("IFRAME");
		// The frame loads the rendered PDF itself - the request above only asked
		// whether it exists, so it drops the body instead of holding two copies.
		expect(frame).toHaveAttribute("src", `${CONTENT_URL}?preview=pdf`);
		expect(cancel).toHaveBeenCalled();
		// The API's own CSP puts the document in an opaque sandbox origin; asking
		// the frame for one too would leave it unable to load the response.
		expect(frame).not.toHaveAttribute("sandbox");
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
