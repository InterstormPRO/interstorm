import { Bug } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { isForbiddenError } from "@/lib/api-error";
import { sendFeedbackReport } from "@/lib/notify";
import { isFeedbackDeliveryReadyCached } from "@/lib/settings-api";

/**
 * Sends the error (message, stack, failed request/response, page path,
 * browser and recent client log) to the admin's feedback inbox. Submits
 * directly rather than through a dialog so it also works where no app
 * provider is mounted (e.g. the root route's own error screen).
 *
 * Renders nothing for a permission (403) error (that's an access decision,
 * not something to report) or until the feedback SMTP settings are configured
 * and an admin has left feedback on.
 */
export function ReportIssueButton({
	error,
	className,
}: {
	error: unknown;
	className?: string;
}) {
	const { t } = useTranslation();
	const [sending, setSending] = useState(false);
	if (!isFeedbackDeliveryReadyCached() || isForbiddenError(error)) return null;
	const handleClick = async () => {
		setSending(true);
		try {
			await sendFeedbackReport(error);
		} finally {
			setSending(false);
		}
	};
	return (
		<Button
			type="button"
			variant="outline"
			size="sm"
			className={className ?? "gap-1.5"}
			disabled={sending}
			onClick={() => void handleClick()}
		>
			{sending ? (
				<Spinner aria-hidden="true" className="size-3.5" />
			) : (
				<Bug className="size-3.5" />
			)}
			{t("common.reportIssue", "Report this issue")}
		</Button>
	);
}
