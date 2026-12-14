import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import {
	type AttachmentLimitsDto,
	attachmentLimitsQueryOptions,
	saveAttachmentLimits,
} from "@/lib/conversation-upload-api";

const MIB = 1024 * 1024;

// The ranges settingsdom puts on the same four numbers, restated here so an
// out-of-size value is refused in the form rather than by a 400 after Save.
// Sizes are edited in MiB — the smallest thing a person uploads is megabytes,
// and the server's byte floor (1 KiB) is far below anything usable anyway.
const FILE_MIB_MIN = 1;
const FILE_MIB_MAX = 256;
const FILES_MIN = 1;
const FILES_MAX = 100;
const TURN_MIB_MIN = 1;
const TURN_MIB_MAX = 1024;
const EXTENSIONS_MAX = 200;
// The presigned path's own ceiling: `attachmentdom.MaxPresignedFileBytes` is the
// hard one the service clamps any larger number to, and 1 MiB is
// `MinAttachmentPresignedFileBytes`. A ceiling under the form's would be a
// second, stricter route to the same place, so the domain refuses it too.
const DIRECT_MIB_MIN = 1;
const DIRECT_MIB_MAX = 50;

/** The blacklist as typed: comma- or newline-separated, lower-cased, without a
 *  leading dot — which is the form `NormalizeBlockedExtensions` stores. */
function parseExtensions(text: string): string[] {
	return [
		...new Set(
			text
				.split(/[\n,]/)
				.map((s) => s.trim().toLowerCase().replace(/^\.+/, ""))
				.filter(Boolean),
		),
	];
}

/** Admin controls over what a person may bring into a dialog from their own
 * disk: the extension blacklist a file must not match, the per-file ceiling,
 * how many files one message may name and their combined size. Files reach a
 * sandbox that executes code, which is why this sits in the security section
 * (and is gated by settings.security:write) rather than with branding. */
export function AttachmentLimitsSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const limitsQuery = useQuery(attachmentLimitsQueryOptions);

	const [extensions, setExtensions] = useState("");
	const [fileMiB, setFileMiB] = useState(FILE_MIB_MAX.toString());
	const [files, setFiles] = useState(FILES_MAX.toString());
	const [turnMiB, setTurnMiB] = useState(TURN_MIB_MAX.toString());
	const [directOn, setDirectOn] = useState(true);
	const [directMiB, setDirectMiB] = useState(String(DIRECT_MIB_MAX));
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		const p = limitsQuery.data;
		if (!p) return;
		setExtensions(p.blocked_extensions.join(", "));
		setFileMiB(String(Math.round(p.max_file_bytes / MIB)));
		setFiles(String(p.max_files_per_turn));
		setTurnMiB(String(Math.round(p.max_turn_bytes / MIB)));
		setDirectOn(p.presigned_enabled === true);
		// A number the server cannot have meant (an older answer omits the field,
		// or the stored row is out of the domain's bounds) shows as the default
		// rather than as a 0 the admin would then save back.
		const reported = Math.round((p.presigned_max_file_bytes ?? 0) / MIB);
		setDirectMiB(
			String(
				reported >= DIRECT_MIB_MIN && reported <= DIRECT_MIB_MAX
					? reported
					: DIRECT_MIB_MAX,
			),
		);
	}, [limitsQuery.data]);

	const parsedExtensions = parseExtensions(extensions);
	const nFile = Number(fileMiB);
	const nFiles = Number(files);
	const nTurn = Number(turnMiB);
	// Integers only: a fraction of a megabyte limit is a typo, and the whole
	// number reaching the server is what keeps the composer's own refusal and
	// the server's agreeing.
	const invalidFile =
		!Number.isInteger(nFile) || nFile < FILE_MIB_MIN || nFile > FILE_MIB_MAX;
	const invalidFiles =
		!Number.isInteger(nFiles) || nFiles < FILES_MIN || nFiles > FILES_MAX;
	const invalidTurn =
		!Number.isInteger(nTurn) || nTurn < TURN_MIB_MIN || nTurn > TURN_MIB_MAX;
	const nDirect = Number(directMiB);
	// Only checked while the path is on, which is what the service enforces: a
	// switched-off transfer keeps its number stored so switching it back on does
	// not silently reset the admin's ceiling to the default.
	const invalidDirect =
		directOn &&
		(!Number.isInteger(nDirect) ||
			nDirect < DIRECT_MIB_MIN ||
			nDirect > DIRECT_MIB_MAX);
	const tooManyExtensions = parsedExtensions.length > EXTENSIONS_MAX;
	const invalid =
		invalidFile ||
		invalidFiles ||
		invalidTurn ||
		invalidDirect ||
		tooManyExtensions;

	const payload: AttachmentLimitsDto | null = invalid
		? null
		: {
				blocked_extensions: parsedExtensions,
				max_file_bytes: nFile * MIB,
				max_files_per_turn: nFiles,
				max_turn_bytes: nTurn * MIB,
				// The PUT replaces the whole policy, so both fields have to travel
				// on every save: leaving them out would switch the direct path off
				// each time somebody edits the file count.
				presigned_enabled: directOn,
				presigned_max_file_bytes: nDirect * MIB,
				updated_at: "",
			};

	const mutation = useMutation({
		meta: { success: "updated", subject: "attachmentLimits" },
		mutationFn: () => {
			if (!payload) throw new Error("attachment limits are invalid");
			return saveAttachmentLimits(payload);
		},
		onSuccess: (saved) => {
			queryClient.setQueryData(attachmentLimitsQueryOptions.queryKey, saved);
			setError(null);
			// Every composer reads the policy to refuse a file before its bytes
			// leave the machine, so a changed ceiling has to be re-read.
			queryClient.invalidateQueries({ queryKey: ["attachment-limits"] });
		},
		onError: () => setError(t("settings.attachLimits.errors.saveFailed")),
	});

	if (limitsQuery.isPending) {
		return <Skeleton className="h-64 w-full rounded-xl" />;
	}
	if (limitsQuery.isError) {
		return (
			<div className="flex flex-col items-start gap-2">
				<InlineNotice tone="error">
					{t("settings.attachLimits.errors.loadFailed")}
				</InlineNotice>
				<ReportIssueButton error={limitsQuery.error} />
			</div>
		);
	}

	const policy = limitsQuery.data;
	const dirty =
		parsedExtensions.join(",") !==
			[...policy.blocked_extensions].sort().join(",") ||
		nFile !== Math.round(policy.max_file_bytes / MIB) ||
		nFiles !== policy.max_files_per_turn ||
		nTurn !== Math.round(policy.max_turn_bytes / MIB) ||
		directOn !== (policy.presigned_enabled === true) ||
		nDirect !== Math.round((policy.presigned_max_file_bytes ?? 0) / MIB);

	return (
		<div className="flex flex-col gap-6">
			<section className="rounded-xl border border-border/60 bg-card p-6">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.attachLimits.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.attachLimits.description")}
				</p>

				<div className="mt-5 flex flex-col gap-5">
					<div>
						<Label htmlFor="attach-blocked-extensions">
							{t("settings.attachLimits.extensions")}
						</Label>
						<Textarea
							id="attach-blocked-extensions"
							rows={3}
							className="mt-1.5 font-mono text-sm"
							value={extensions}
							onChange={(e) => setExtensions(e.target.value)}
						/>
						<p className="mt-1.5 text-xs text-muted-foreground">
							{t("settings.attachLimits.extensionsHint")}
						</p>
						{tooManyExtensions ? (
							<InlineNotice tone="warning" className="mt-2">
								{t("settings.attachLimits.tooManyExtensions", {
									count: EXTENSIONS_MAX,
								})}
							</InlineNotice>
						) : null}
					</div>

					<div className="grid gap-5 sm:grid-cols-3">
						<div>
							<Label htmlFor="attach-max-file">
								{t("settings.attachLimits.maxFile")}
							</Label>
							<div className="mt-1.5 flex items-center gap-2">
								<Input
									id="attach-max-file"
									type="number"
									min={FILE_MIB_MIN}
									max={FILE_MIB_MAX}
									step={1}
									className="w-24"
									value={fileMiB}
									onChange={(e) => setFileMiB(e.target.value)}
								/>
								<span className="text-xs text-muted-foreground">
									{t("settings.attachLimits.unitMiB")}
								</span>
							</div>
						</div>
						<div>
							<Label htmlFor="attach-max-files">
								{t("settings.attachLimits.maxFiles")}
							</Label>
							<Input
								id="attach-max-files"
								type="number"
								min={FILES_MIN}
								max={FILES_MAX}
								step={1}
								className="mt-1.5 w-24"
								value={files}
								onChange={(e) => setFiles(e.target.value)}
							/>
						</div>
						<div>
							<Label htmlFor="attach-max-turn">
								{t("settings.attachLimits.maxTurn")}
							</Label>
							<div className="mt-1.5 flex items-center gap-2">
								<Input
									id="attach-max-turn"
									type="number"
									min={TURN_MIB_MIN}
									max={TURN_MIB_MAX}
									step={1}
									className="w-24"
									value={turnMiB}
									onChange={(e) => setTurnMiB(e.target.value)}
								/>
								<span className="text-xs text-muted-foreground">
									{t("settings.attachLimits.unitMiB")}
								</span>
							</div>
						</div>
					</div>
					{invalidFile || invalidFiles || invalidTurn || invalidDirect ? (
						<InlineNotice tone="warning">
							{invalidFile
								? t("settings.attachLimits.outOfRange", {
										min: FILE_MIB_MIN,
										max: FILE_MIB_MAX,
									})
								: invalidFiles
									? t("settings.attachLimits.outOfRange", {
											min: FILES_MIN,
											max: FILES_MAX,
										})
									: invalidDirect
										? t("settings.attachLimits.outOfRange", {
												min: DIRECT_MIB_MIN,
												max: DIRECT_MIB_MAX,
											})
										: t("settings.attachLimits.outOfRange", {
												min: TURN_MIB_MIN,
												max: TURN_MIB_MAX,
											})}
						</InlineNotice>
					) : null}

					<div className="rounded-lg border border-border/60 p-4">
						<div className="flex items-start justify-between gap-4">
							<div>
								<Label htmlFor="attach-direct-enabled">
									{t("settings.attachLimits.direct")}
								</Label>
								<p className="mt-1.5 text-xs text-muted-foreground">
									{t("settings.attachLimits.directHint")}
								</p>
							</div>
							<Switch
								id="attach-direct-enabled"
								checked={directOn}
								onCheckedChange={setDirectOn}
							/>
						</div>
						<div className="mt-4 flex items-center gap-2">
							<Label
								htmlFor="attach-direct-max-file"
								className="text-xs text-muted-foreground"
							>
								{t("settings.attachLimits.directMax")}
							</Label>
							<Input
								id="attach-direct-max-file"
								type="number"
								min={DIRECT_MIB_MIN}
								max={DIRECT_MIB_MAX}
								step={1}
								className="w-24"
								value={directMiB}
								onChange={(e) => setDirectMiB(e.target.value)}
							/>
							<span className="text-xs text-muted-foreground">
								{t("settings.attachLimits.unitMiB")}
							</span>
						</div>
					</div>
				</div>
			</section>

			{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}

			<div className="flex items-center gap-2">
				<Button
					size="sm"
					disabled={!dirty || invalid || mutation.isPending}
					onClick={() => mutation.mutate()}
					className="gap-1.5"
				>
					{mutation.isPending ? (
						<Spinner aria-hidden="true" className="size-3.5" />
					) : null}
					{t("settings.general.save")}
				</Button>
			</div>
		</div>
	);
}
