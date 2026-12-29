import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockGet, mockPut, mockDelete } = vi.hoisted(() => ({
	mockGet: vi.fn(),
	mockPut: vi.fn(),
	mockDelete: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			get: mockGet,
			put: mockPut,
			delete: mockDelete,
		},
	},
}));

import {
	deleteMailOAuthApplication,
	listMailOAuthApplications,
	putMailOAuthApplication,
} from "./mail-api";

const OAUTH_BASE = "/admin/settings/mail/oauth";

describe("mail OAuth applications api", () => {
	beforeEach(() => {
		mockGet.mockReset();
		mockPut.mockReset();
		mockDelete.mockReset();
	});

	it("lists applications under the admin settings route", async () => {
		mockGet.mockResolvedValue({ data: { data: { items: [] } } });

		await expect(listMailOAuthApplications()).resolves.toEqual([]);
		expect(mockGet).toHaveBeenCalledWith(OAUTH_BASE);
	});

	it("saves an application under the admin settings route", async () => {
		const application = {
			provider: "o365",
			client_id: "cid",
			client_secret: null,
			has_credential: false,
			redirect_url: "",
			authorize_url: "",
			token_url: "",
			scopes: [],
			updated_by: null,
			updated_at: "2026-01-01T00:00:00Z",
		};
		mockPut.mockResolvedValue({ data: { data: application } });

		await expect(
			putMailOAuthApplication({ provider: "o365", client_id: "cid" }),
		).resolves.toEqual(application);
		expect(mockPut).toHaveBeenCalledWith(OAUTH_BASE, {
			provider: "o365",
			client_id: "cid",
		});
	});

	it("deletes an application under the admin settings route", async () => {
		mockDelete.mockResolvedValue({ data: undefined });

		await deleteMailOAuthApplication("yandex360");
		expect(mockDelete).toHaveBeenCalledWith(`${OAUTH_BASE}/yandex360`);
	});
});
