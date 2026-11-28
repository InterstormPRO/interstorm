import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { FileText, RefreshCw, Sparkles } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MeetingProtocolEditor } from "@/components/projects/meetings/meeting-protocol-editor";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	generateMeetingProtocol,
	type Meeting,
	meetingCapabilitiesQueryOptions,
	meetingProtocolQueryOptions,
	meetingQueryKeys,
	useMeetingProtocol,
	useProtocolTemplates,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

/**
 * The protocol panel of one meeting.
 *
 * A protocol is written only when someone asks for it: the panel offers a
 * template and a create button, then follows the generation the worker is
 * running. When the provider fails, the protocol falls back to the built-in
 * base one and carries a notice explaining why, so the page always ends up
 * with something to show.
 */
export function MeetingProtocolPanel({
	projectId,
	meeting,
	canWrite,
}: {
	projectId: string;
	meeting: Meeting;
	canWrite: boolean;
}) {
	const { t } = useTranslation("meetings");
	const queryClient = useQueryClient();
	const ready = meeting.transcription_status === "ready";

	// Polling continues after a reload while a generation is in flight, hence
	// the status check rather than merely "the transcript is ready".
	const protocolQuery = useMeetingProtocol(
		projectId,
		meeting.id,
		ready || meeting.protocol_generation_status !== "none",
	);
	const templates = useProtocolTemplates(projectId, ready);
	const capabilities = useQuery(meetingCapabilitiesQueryOptions(projectId));

	const [chosenTemplateId, setChosenTemplateId] = useState<string | null>(null);
	const [generateError, setGenerateError] = useState<string | null>(null);

	const protocol = protocolQuery.data;
	const status =
		protocol?.generation_status ?? meeting.protocol_generation_status;
	const generating = status === "queued" || status === "running";
	const markdown = protocol?.markdown ?? "";
	const notice = protocol?.notice ?? meeting.protocol_generation_notice ?? "";

	const templateItems = templates.data?.items ?? [];
	const selectedTemplate =
		templateItems.find(
			(template) =>
				template.id === (chosenTemplateId ?? protocol?.template_id ?? ""),
		) ??
		templateItems.find((template) => template.is_default) ??
		templateItems.find((template) => template.built_in) ??
		null;

	const generateMutation = useMutation({
		mutationFn: () =>
			generateMeetingProtocol(
				projectId,
				meeting.id,
				// The built-in base template is "no template": the API resolves
				// the project default and then the base one itself.
				selectedTemplate && !selectedTemplate.built_in
					? selectedTemplate.id
					: null,
			),
		onSuccess: () => {
			setGenerateError(null);
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meeting.id),
			});
			void queryClient.invalidateQueries({
				queryKey: meetingProtocolQueryOptions(projectId, meeting.id).queryKey,
			});
		},
		onError: (error) => {
			const message = protocolErrorMessage(error, t);
			if (message) {
				setGenerateError(message);
				return;
			}
			notifyError(error, t("protocol.generateFailed"));
		},
	});

	const llmReady = capabilities.data?.llm_ready !== false;

	return (
		<section className="space-y-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="min-w-0">
					<h2 className="flex items-center gap-2 text-sm font-semibold">
						<FileText className="size-4 text-primary" />
						{t("protocol.title")}
					</h2>
					{protocol?.template_name && markdown ? (
						<p className="mt-0.5 text-xs text-muted-foreground">
							{t("protocol.basedOn", { template: protocol.template_name })}
						</p>
					) : null}
				</div>
				{canWrite ? (
					<div className="flex flex-wrap items-center gap-2">
						{ready && templateItems.length > 0 && (markdown || generating) ? (
							<Select
								value={selectedTemplate?.id ?? ""}
								onValueChange={(value) => setChosenTemplateId(value ?? null)}
							>
								<SelectTrigger size="sm" className="w-52">
									<SelectValue placeholder={t("protocol.template")} />
								</SelectTrigger>
								<SelectContent>
									{templateItems.map((template) => (
										<SelectItem key={template.id} value={template.id}>
											{template.built_in
												? t("protocol.baseTemplate")
												: template.name}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						) : null}
						<Button
							size="sm"
							variant={markdown ? "outline" : "default"}
							disabled={!ready || generating || generateMutation.isPending}
							onClick={() => generateMutation.mutate()}
						>
							{generateMutation.isPending || generating ? (
								<Spinner className="size-3.5" />
							) : markdown ? (
								<RefreshCw className="size-3.5" />
							) : (
								<Sparkles className="size-3.5" />
							)}
							{t(markdown ? "protocol.regenerate" : "protocol.generate")}
						</Button>
					</div>
				) : null}
			</div>

			{!ready ? (
				<InlineNotice tone="info">
					{meeting.transcription_status === "failed"
						? t("protocol.empty.transcriptionFailed")
						: t("protocol.empty.transcriptionPending")}
				</InlineNotice>
			) : null}

			{generating ? (
				<InlineNotice tone="info">{t("protocol.generatingHint")}</InlineNotice>
			) : null}

			{notice && !generating ? (
				<InlineNotice tone="warning">
					{t("protocol.baseNotice", { reason: notice })}
				</InlineNotice>
			) : null}

			{!llmReady && !generating && !notice && ready ? (
				<InlineNotice tone="info">{t("protocol.providerMissing")}</InlineNotice>
			) : null}

			{generateError ? (
				<InlineNotice tone="error">{generateError}</InlineNotice>
			) : null}

			{markdown && protocol ? (
				<MeetingProtocolEditor
					projectId={projectId}
					meeting={meeting}
					protocol={protocol}
					canWrite={canWrite}
				/>
			) : (
				<div className="rounded-xl border border-dashed bg-muted/20 p-6 text-center">
					<FileText className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium">
						{t("protocol.empty.title")}
					</p>
					<p className="mt-1 text-xs text-muted-foreground">
						{!canWrite
							? t("protocol.empty.readOnly")
							: ready
								? t("protocol.empty.description")
								: t("protocol.empty.transcriptionPending")}
					</p>
				</div>
			)}
		</section>
	);
}

/**
 * The codes the panel explains itself; anything else is a notification.
 * Returning null means "let the caller notify".
 */
function protocolErrorMessage(
	error: unknown,
	t: TFunction<"meetings">,
): string | null {
	const code = getApiErrorCode(error);
	if (code === ApiErrorCode.MeetingProtocolBusy) return t("protocol.busy");
	if (code === ApiErrorCode.MeetingProtocolNotReady) {
		return t("protocol.empty.transcriptionPending");
	}
	if (code === ApiErrorCode.MeetingProtocolTemplateNotFound) {
		return t("protocol.templateMissing");
	}
	return null;
}
