import { useQueryClient } from "@tanstack/react-query";
import { AlertCircle, CheckCircle2 } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import {
	DRIVE_SETTINGS_PATH,
	type DriveOAuthResult,
	driveAccountsQueryOptions,
	driveConnectionsQueryOptions,
	finishDriveOAuth,
	takeDriveReturn,
} from "@/lib/drive-api";

/** One call per distinct callback URL: the state carries a single-use
 * authorization code, so a second attempt (StrictMode's double mount, a reload)
 * must reuse the first attempt's outcome instead of re-sending the code. */
const inflight = new Map<string, Promise<DriveOAuthResult>>();

function complete(state: string, code: string): Promise<DriveOAuthResult> {
	const existing = inflight.get(state);
	if (existing) return existing;
	const p = finishDriveOAuth(state, code);
	inflight.set(state, p);
	return p;
}

/**
 * Where Yandex sends the browser after the user granted read access. It hands
 * the two parameters to the API, which verifies the signed state, exchanges the
 * code and stores the credential on whichever row the state names, then sends
 * the user back to the page the flow started from.
 *
 * The parameters are read from the raw query string, not from the router's
 * parsed search: the router would turn a numeric-looking code into a number.
 */
export function DriveOAuthCallback({ search }: { search: string }) {
	const { t } = useTranslation("profile");
	const queryClient = useQueryClient();
	const [state, setState] = useState<"working" | "done" | "failed">("working");
	const [backTo, setBackTo] = useState(DRIVE_SETTINGS_PATH);

	useEffect(() => {
		const params = new URLSearchParams(search);
		const signed = params.get("state") ?? "";
		const code = params.get("code") ?? "";
		const denied = params.get("error") ?? "";
		// The note is keyed by the state, and the state is the one thing that
		// survives even when the provider reports a refusal instead of a code.
		const remembered = signed ? takeDriveReturn(signed) : null;
		if (remembered) setBackTo(remembered);
		if (!signed || (!code && !denied)) {
			setState("failed");
			return;
		}
		if (denied || !code) {
			setState("failed");
			return;
		}
		let cancelled = false;
		complete(signed, code)
			.then(() => {
				if (cancelled) return;
				void queryClient.invalidateQueries({
					queryKey: driveAccountsQueryOptions().queryKey,
				});
				void queryClient.invalidateQueries({
					queryKey: driveConnectionsQueryOptions().queryKey,
				});
				setState("done");
			})
			.catch(() => {
				if (!cancelled) setState("failed");
			});
		return () => {
			cancelled = true;
		};
	}, [search, queryClient]);

	const back = () => window.location.assign(backTo);

	if (state === "working") {
		return (
			<div className="flex flex-1 items-center justify-center p-6">
				<div className="flex flex-col items-center gap-3 text-center">
					<Spinner aria-hidden="true" className="size-8 text-primary" />
					<h1 className="text-lg font-semibold">
						{t("drive.callback.working")}
					</h1>
					<p className="text-sm text-muted-foreground">
						{t("drive.callback.workingHint")}
					</p>
				</div>
			</div>
		);
	}

	if (state === "failed") {
		return (
			<div className="flex flex-1 items-center justify-center p-6">
				<div
					role="alert"
					className="flex max-w-md flex-col items-center gap-3 text-center"
				>
					<AlertCircle className="size-8 text-destructive" />
					<h1 className="text-lg font-semibold">
						{t("drive.callback.failedTitle")}
					</h1>
					<p className="text-sm text-muted-foreground">
						{t("drive.callback.failedHint")}
					</p>
					<Button onClick={back}>{t("drive.callback.back")}</Button>
				</div>
			</div>
		);
	}

	return (
		<div className="flex flex-1 items-center justify-center p-6">
			<div className="flex max-w-md flex-col items-center gap-3 text-center">
				<CheckCircle2 className="size-8 text-primary" />
				<h1 className="text-lg font-semibold">
					{t("drive.callback.doneTitle")}
				</h1>
				<p className="text-sm text-muted-foreground">
					{t("drive.callback.doneHint")}
				</p>
				<Button onClick={back}>{t("drive.callback.back")}</Button>
			</div>
		</div>
	);
}
