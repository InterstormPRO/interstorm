import { toast } from "@/components/ui/toast";
import i18n from "@/i18n";
import { getApiErrorMessage, isForbiddenError } from "@/lib/api-error";
import { submitErrorReport } from "@/lib/feedback";
import { isFeedbackDeliveryReadyCached } from "@/lib/settings-api";

/**
 * Sends an error report to the admin's feedback inbox and reports the
 * outcome in a toast, so clicking "Report this issue" never fails silently.
 */
export async function sendFeedbackReport(error: unknown): Promise<boolean> {
	try {
		await submitErrorReport(error);
		toast.add({
			type: "success",
			title: i18n.t("common.reportSent"),
			description: i18n.t("common.reportSentDescription"),
		});
		return true;
	} catch (submitError) {
		toast.add({
			type: "error",
			title: i18n.t("common.reportFailed"),
			description:
				getApiErrorMessage(submitError) ??
				i18n.t("common.reportFailedDescription"),
		});
		return false;
	}
}

/**
 * Error toast. When there is an underlying `error` it also offers a
 * "Report this issue" button that mails the error to the admin (same feature
 * as the error screens) — unless an admin turned feedback off, the feedback
 * SMTP settings are not configured yet, or the error is a 403, which is an
 * access decision rather than a bug.
 *
 * `title` is the translated headline; `description` defaults to the server's
 * message, if any.
 */
export function showErrorToast({
	title,
	description,
	error,
}: {
	title?: string;
	description?: string;
	error?: unknown;
}): void {
	const canReport =
		error !== undefined &&
		isFeedbackDeliveryReadyCached() &&
		!isForbiddenError(error);
	// An explicit empty description suppresses the server message (used when
	// the title already is that message).
	const detail =
		description !== undefined
			? description || undefined
			: error !== undefined
				? (getApiErrorMessage(error) ?? undefined)
				: undefined;
	toast.add({
		type: "error",
		title: title ?? i18n.t("common.somethingWentWrong"),
		description: detail,
		timeout: 8000,
		...(canReport
			? {
					actionProps: {
						children: i18n.t("common.reportIssue"),
						onClick: () => {
							void sendFeedbackReport(error);
						},
					},
				}
			: {}),
	});
}

/**
 * Error toast for components that handle a failure themselves (their own
 * `onError`) but have no form or dialog to show it in.
 */
export function notifyError(error: unknown, title?: string): void {
	showErrorToast({ title, error });
}
