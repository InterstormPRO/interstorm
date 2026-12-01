import { describe, expect, it } from "vitest";

import { docautoFormBody } from "./docauto-api";

// The payload part has to arrive as a form field. Sent as a Blob it carries no
// name of its own, the browser labels it filename="blob", and the server then
// reads it as an uploaded file — so the form is created without ever seeing
// its own JSON ("the payload part is empty").
describe("docautoFormBody", () => {
	it("sends the payload as a plain field next to the template", () => {
		const template = new File([new Uint8Array([1, 2, 3])], "po.docx");
		const body = docautoFormBody(
			{ name: "purchase order", fields: [{ key: "number" }] },
			template,
		) as FormData;

		expect(body).toBeInstanceOf(FormData);
		const payload = body.get("payload");
		expect(typeof payload).toBe("string");
		expect(JSON.parse(payload as string)).toEqual({
			name: "purchase order",
			fields: [{ key: "number" }],
		});
		expect(body.get("template")).toBe(template);
	});

	it("sends the payload as JSON itself when there is no template", () => {
		expect(docautoFormBody({ name: "quote" })).toEqual({ name: "quote" });
	});
});
