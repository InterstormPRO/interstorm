import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Eye, Pencil, Save } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
	getMeetingArtifactURL,
	type Meeting,
	type MeetingProtocolView,
	meetingProtocolQueryOptions,
	meetingQueryKeys,
	meetingTranscriptQueryOptions,
	updateMeetingProtocol,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";
import {
	buildTranscriptMarkdown,
	downloadTextFile,
	formatTimestamp,
	transcriptFileName,
} from "./transcript-download";

export function MeetingProtocolEditor({
	projectId,
	meeting,
	protocol,
	canWrite,
}: {
	projectId: string;
	meeting: Meeting;
	/** The stored protocol. Generation state is owned by the panel around it. */
	protocol: MeetingProtocolView;
	canWrite: boolean;
}) {
	const { t, i18n } = useTranslation("meetings");
	const queryClient = useQueryClient();
	const [markdown, setMarkdown] = useState(protocol.markdown);
	const [preview, setPreview] = useState(false);

	const transcriptQuery = useQuery({
		...meetingTranscriptQueryOptions(projectId, meeting.id),
		enabled: meeting.transcription_status === "ready",
	});

	// A regenerated protocol replaces the buffer, so the editor follows the
	// server copy until the next edit.
	useEffect(() => {
		setMarkdown(protocol.markdown);
	}, [protocol.markdown]);

	const saveMutation = useMutation({
		mutationFn: () => updateMeetingProtocol(projectId, meeting.id, markdown),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meeting.id),
			});
			void queryClient.invalidateQueries({
				queryKey: meetingProtocolQueryOptions(projectId, meeting.id).queryKey,
			});
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "tasks"],
			});
			if (meeting.source_task_id) {
				void queryClient.invalidateQueries({
					queryKey: ["projects", projectId, "tasks", meeting.source_task_id],
				});
			}
		},
		onError: (error) => notifyError(error, t("protocol.saveFailed")),
	});

	async function downloadProtocol() {
		try {
			const url = await getMeetingArtifactURL(
				projectId,
				meeting.id,
				"protocol",
			);
			window.open(url, "_blank", "noopener,noreferrer");
		} catch (error) {
			notifyError(error, t("protocol.downloadFailed"));
		}
	}

	// The transcript is already on screen, so the export is assembled here
	// instead of asking the server for another artifact.
	const transcript = transcriptQuery.data;
	const hasTranscript =
		!!transcript &&
		(transcript.segments.length > 0 || transcript.text.trim() !== "");

	function downloadTranscript() {
		if (!transcript) return;
		try {
			downloadTextFile(
				transcriptFileName(meeting),
				"text/markdown;charset=utf-8",
				buildTranscriptMarkdown(meeting, transcript, {
					untitled: t("page.title"),
					status: t(`status.meeting.${meeting.status}`),
					duration: t("page.duration", {
						minutes: meeting.duration_minutes,
					}),
					locale: i18n.language,
				}),
			);
		} catch (error) {
			notifyError(error, t("detail.downloadFailed"));
		}
	}

	return (
		<Tabs defaultValue="protocol">
			<TabsList>
				<TabsTrigger value="protocol">{t("protocol.tab")}</TabsTrigger>
				<TabsTrigger value="transcript">{t("transcript.tab")}</TabsTrigger>
			</TabsList>
			<TabsContent value="protocol" className="pt-3">
				<div className="overflow-hidden rounded-xl border border-border/60">
					<div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 bg-muted/20 px-3 py-2">
						<span className="text-xs text-muted-foreground">
							{t("protocol.markdownHint")}
						</span>
						<div className="flex items-center gap-1">
							{canWrite && (
								<Button
									size="sm"
									variant="ghost"
									onClick={() => setPreview((value) => !value)}
								>
									{preview ? (
										<Pencil className="size-3.5" />
									) : (
										<Eye className="size-3.5" />
									)}
									{t(preview ? "protocol.edit" : "protocol.preview")}
								</Button>
							)}
							<Button
								size="sm"
								variant="ghost"
								onClick={() => void downloadProtocol()}
							>
								<Download className="size-3.5" />
								{t("protocol.download")}
							</Button>
							{canWrite && (
								<Button
									size="sm"
									onClick={() => saveMutation.mutate()}
									disabled={
										saveMutation.isPending || markdown === protocol.markdown
									}
								>
									{saveMutation.isPending ? (
										<Spinner className="size-3.5" />
									) : (
										<Save className="size-3.5" />
									)}
									{t("protocol.save")}
								</Button>
							)}
						</div>
					</div>
					{canWrite && !preview ? (
						<Textarea
							value={markdown}
							onChange={(event) => setMarkdown(event.target.value)}
							className="min-h-80 resize-y rounded-none border-0 font-mono text-sm"
							aria-label={t("protocol.markdown")}
						/>
					) : (
						<div className="prose prose-sm dark:prose-invert max-w-none p-5">
							<ReactMarkdown remarkPlugins={[remarkGfm]}>
								{markdown}
							</ReactMarkdown>
						</div>
					)}
				</div>
			</TabsContent>
			<TabsContent value="transcript" className="pt-3">
				<div className="flex items-center justify-end">
					<Button
						size="sm"
						variant="ghost"
						disabled={!hasTranscript}
						onClick={downloadTranscript}
					>
						<Download className="size-3.5" />
						{t("transcript.download")}
					</Button>
				</div>
				{transcriptQuery.isLoading ? (
					<div className="flex justify-center py-10">
						<Spinner />
					</div>
				) : transcriptQuery.isError || !transcript ? (
					<p className="text-sm text-destructive">
						{t("transcript.loadFailed")}
					</p>
				) : (
					<div className="max-h-[28rem] space-y-3 overflow-y-auto rounded-xl border border-border/60 p-4">
						{transcript.segments.map((segment) => (
							<div
								key={`${segment.start}-${segment.end}-${segment.text}`}
								className="flex gap-3 text-sm"
							>
								<span className="shrink-0 font-mono text-xs text-muted-foreground">
									{formatTimestamp(segment.start)}
								</span>
								<p>{segment.text}</p>
							</div>
						))}
						{transcript.segments.length === 0 && (
							<p className="whitespace-pre-wrap text-sm">{transcript.text}</p>
						)}
					</div>
				)}
			</TabsContent>
		</Tabs>
	);
}
