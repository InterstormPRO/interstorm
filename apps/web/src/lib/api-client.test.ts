import axios from "axios";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("axios", () => ({
	default: {
		create: vi.fn(() => ({
			interceptors: {
				request: { use: vi.fn() },
				response: { use: vi.fn() },
			},
			request: vi.fn(),
			post: vi.fn(),
		})),
	},
}));

import { ApiClient } from "./api-client";
import { setCollabSocketProvider } from "./client-ops";

type ResponseErrorHandler = (error: {
	config: { url?: string; _retry?: boolean };
	response?: { status?: number };
}) => Promise<unknown>;

type MockAxiosInstance = {
	interceptors: {
		request: {
			use: ReturnType<typeof vi.fn>;
		};
		response: {
			use: ReturnType<typeof vi.fn>;
		};
	};
	request: ReturnType<typeof vi.fn>;
	post: ReturnType<typeof vi.fn>;
};

function createAxiosInstanceMock(): MockAxiosInstance {
	return {
		interceptors: {
			request: {
				use: vi.fn(),
			},
			response: {
				use: vi.fn(),
			},
		},
		request: vi.fn(),
		post: vi.fn(),
	};
}

function getResponseErrorHandler(mockInstance: MockAxiosInstance) {
	return mockInstance.interceptors.response.use.mock
		.calls[0][1] as ResponseErrorHandler;
}

describe("ApiClient", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("creates axios instance with API defaults", () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		new ApiClient();

		expect(axios.create).toHaveBeenCalledWith({
			baseURL: "http://localhost:3000/api/v1",
			withCredentials: true,
			headers: {
				"Content-Type": "application/json",
			},
		});
		expect(mockInstance.interceptors.request.use).toHaveBeenCalledTimes(1);
		expect(mockInstance.interceptors.response.use).toHaveBeenCalledTimes(1);
	});

	it("rejects non-401 responses without refresh", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);
		const error = {
			config: { url: "/users/me" },
			response: { status: 500 },
		};

		await expect(onResponseError(error)).rejects.toBe(error);
		expect(mockInstance.post).not.toHaveBeenCalled();
		expect(mockInstance.request).not.toHaveBeenCalled();
	});

	it("rejects auth endpoint 401 errors without refresh", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);
		const error = {
			config: { url: "/auth/login" },
			response: { status: 401 },
		};

		await expect(onResponseError(error)).rejects.toBe(error);
		expect(mockInstance.post).not.toHaveBeenCalled();
		expect(mockInstance.request).not.toHaveBeenCalled();
	});

	it.each([
		"/auth/mfa/verify",
		"/auth/mfa/setup",
		"/auth/mfa/setup/confirm",
	])("passes a wrong-code 401 from %s through without refreshing", async (url) => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);
		const error = {
			config: { url },
			response: { status: 401, data: { error_code: "AUTH_MFA_INVALID_CODE" } },
		};

		await expect(onResponseError(error)).rejects.toBe(error);
		expect(mockInstance.post).not.toHaveBeenCalled();
		expect(mockInstance.request).not.toHaveBeenCalled();
	});

	it("refreshes and retries a 401 request once", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		mockInstance.post.mockResolvedValue({});
		mockInstance.request.mockResolvedValue({ data: { ok: true } });

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);
		const originalRequest: { url: string; _retry?: boolean } = {
			url: "/users/me",
		};

		await expect(
			onResponseError({ config: originalRequest, response: { status: 401 } }),
		).resolves.toEqual({ data: { ok: true } });

		expect(mockInstance.post).toHaveBeenCalledWith("/auth/refresh");
		expect(originalRequest._retry).toBe(true);
		expect(mockInstance.request).toHaveBeenCalledWith(originalRequest);
	});

	it("queues concurrent 401 requests while refresh is in flight", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		let resolveRefresh: (() => void) | undefined;
		const refreshPromise = new Promise<void>((resolve) => {
			resolveRefresh = resolve;
		});

		mockInstance.post.mockReturnValue(refreshPromise);
		mockInstance.request.mockImplementation((config: { url?: string }) => {
			if (config.url === "/users/me") {
				return Promise.resolve({ data: { first: true } });
			}

			if (config.url === "/projects") {
				return Promise.resolve({ data: { queued: true } });
			}

			return Promise.resolve({ data: { ok: true } });
		});

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);

		const first = onResponseError({
			config: { url: "/users/me" },
			response: { status: 401 },
		});

		const queued = onResponseError({
			config: { url: "/projects" },
			response: { status: 401 },
		});

		resolveRefresh?.();

		await expect(first).resolves.toEqual({ data: { first: true } });
		await expect(queued).resolves.toEqual({ data: { queued: true } });

		expect(mockInstance.post).toHaveBeenCalledTimes(1);
		expect(mockInstance.request).toHaveBeenCalledTimes(2);
	});

	it("rejects with refresh error and allows future retries", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		const refreshError = new Error("refresh failed");
		mockInstance.post
			.mockRejectedValueOnce(refreshError)
			.mockResolvedValueOnce({});
		mockInstance.request.mockResolvedValue({ data: { ok: true } });

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);

		await expect(
			onResponseError({
				config: { url: "/users/me" },
				response: { status: 401 },
			}),
		).rejects.toBe(refreshError);

		await expect(
			onResponseError({
				config: { url: "/users/me" },
				response: { status: 401 },
			}),
		).resolves.toEqual({ data: { ok: true } });

		expect(mockInstance.post).toHaveBeenCalledTimes(2);
	});

	it("does not retry if request is already marked as retried", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);

		new ApiClient();
		const onResponseError = getResponseErrorHandler(mockInstance);
		const error = {
			config: { url: "/users/me", _retry: true },
			response: { status: 401 },
		};

		await expect(onResponseError(error)).rejects.toBe(error);
		expect(mockInstance.post).not.toHaveBeenCalled();
		expect(mockInstance.request).not.toHaveBeenCalled();
	});
});

describe("ApiClient request stamping", () => {
	type Config = {
		method?: string;
		data?: unknown;
		headers: {
			has: (k: string) => boolean;
			set: (k: string, v: string) => void;
			get: (k: string) => string | undefined;
			delete: (k: string) => void;
		};
	};
	// AxiosHeaders matches header names case-insensitively, so the fake does too:
	// a test must not pass by spelling a header differently from the code under
	// test.
	const headers = (initial: Record<string, string> = {}) => {
		const m = new Map<string, string>();
		const key = (k: string) => k.toLowerCase();
		for (const [name, value] of Object.entries(initial))
			m.set(key(name), value);
		return {
			has: (k: string) => m.has(key(k)),
			set: (k: string, v: string) => void m.set(key(k), v),
			get: (k: string) => m.get(key(k)),
			delete: (k: string) => void m.delete(key(k)),
		};
	};
	function requestHandler() {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		new ApiClient();
		return mockInstance.interceptors.request.use.mock.calls[0][0] as (
			c: Config,
		) => Config;
	}

	it("names the connected realtime socket on mutations only", () => {
		setCollabSocketProvider(() => "sock-1");
		const handle = requestHandler();
		const patch = handle({ method: "patch", headers: headers() });
		expect(patch.headers.get("X-Collab-Socket")).toBe("sock-1");
		const get = handle({ method: "get", headers: headers() });
		expect(get.headers.has("X-Collab-Socket")).toBe(false);
		setCollabSocketProvider(null);
	});

	it("sends no socket header when the tab has no connected socket", () => {
		setCollabSocketProvider(() => undefined);
		const handle = requestHandler();
		const post = handle({ method: "post", headers: headers() });
		expect(post.headers.has("X-Collab-Socket")).toBe(false);
		expect(post.headers.has("X-Client-Op-Id")).toBe(true);
		setCollabSocketProvider(null);
	});

	// A FormData body under the instance's JSON default never reaches the network
	// as a form: axios serialises it into {"file":{}} and the server answers that
	// it is not a readable multipart form. This is what broke every skill upload.
	it("drops the JSON default from a FormData body so it leaves as multipart", () => {
		const handle = requestHandler();
		const form = new FormData();
		form.append("file", new File(["PK"], "skill.zip"));

		const config = handle({
			method: "post",
			data: form,
			headers: headers({ "Content-Type": "application/json" }),
		});

		expect(config.headers.get("Content-Type")).toBeUndefined();
		// The body is still the form, not a JSON string of it.
		expect(config.data).toBe(form);
	});

	it("keeps a multipart header a caller set on purpose", () => {
		const handle = requestHandler();
		const form = new FormData();
		form.append("files", new File(["---\nname: skill\n---"], "SKILL.md"));

		const config = handle({
			method: "post",
			data: form,
			headers: headers({ "Content-Type": "multipart/form-data" }),
		});

		expect(config.headers.get("Content-Type")).toBe("multipart/form-data");
	});

	it("leaves an ordinary JSON body's content type alone", () => {
		const handle = requestHandler();

		const config = handle({
			method: "post",
			data: { name: "agent" },
			headers: headers({ "Content-Type": "application/json" }),
		});

		expect(config.headers.get("Content-Type")).toBe("application/json");
	});
});

describe("ApiClient.refreshSession", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("shares one POST /auth/refresh between concurrent callers, so the rotating refresh token is used once", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		let resolveRefresh: (() => void) | undefined;
		mockInstance.post.mockReturnValue(
			new Promise<void>((resolve) => {
				resolveRefresh = resolve;
			}),
		);

		const client = new ApiClient();
		const first = client.refreshSession();
		const second = client.refreshSession();
		resolveRefresh?.();
		await Promise.all([first, second]);

		expect(mockInstance.post).toHaveBeenCalledTimes(1);

		// A later refresh is a new request.
		mockInstance.post.mockResolvedValue({});
		await client.refreshSession();
		expect(mockInstance.post).toHaveBeenCalledTimes(2);
	});

	it("does not notify onTokenRefreshed listeners (the caller reconnects itself)", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		mockInstance.post.mockResolvedValue({});
		const { onTokenRefreshed } = await import("./api-client");
		const listener = vi.fn();
		const off = onTokenRefreshed(listener);

		await new ApiClient().refreshSession();

		expect(listener).not.toHaveBeenCalled();
		off();
	});

	it("rejects when the refresh fails and allows a retry afterwards", async () => {
		const mockInstance = createAxiosInstanceMock();
		vi.mocked(axios.create).mockReturnValue(mockInstance as never);
		mockInstance.post.mockRejectedValueOnce(new Error("expired"));
		mockInstance.post.mockResolvedValueOnce({});

		const client = new ApiClient();
		await expect(client.refreshSession()).rejects.toThrow("expired");
		await expect(client.refreshSession()).resolves.toBeUndefined();
	});
});
