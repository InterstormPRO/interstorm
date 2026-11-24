import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Eye, FileText, Pencil, Save } from "lucide-react";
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
	getMeetingProtocol,
	getMeetingTranscript,
	type Meeting,
	meetingQueryKeys,
	updateMeetingProtocol,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

function formatTimestamp(seconds: number): string {
	const minutes = Math.floor(seconds / 60);
	const remaining = Math.floor(seconds % 60);
	return `${minutes}:${remaining.toString().padStart(2, "0")}`;
}

export function MeetingProtocolEditor({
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
	const [markdown, setMarkdown] = useState("");
	const [preview, setPreview] = useState(false);
	const ready = meeting.transcription_status === "ready";

	const protocolQuery = useQuery({
		queryKey: [...meetingQueryKeys.detail(projectId, meeting.id), "protocol"],
		queryFn: () => getMeetingProtocol(projectId, meeting.id),
		enabled: ready,
	});
	const transcriptQuery = useQuery({
		queryKey: [...meetingQueryKeys.detail(projectId, meeting.id), "transcript"],
		queryFn: () => getMeetingTranscript(projectId, meeting.id),
		enabled: ready,
	});

	useEffect(() => {
		if (protocolQuery.data !== undefined) setMarkdown(protocolQuery.data);
	}, [protocolQuery.data]);

	const saveMutation = useMutation({
		mutationFn: () => updateMeetingProtocol(projectId, meeting.id, markdown),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meeting.id),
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
			const url = await getMeetingArtifactURL(projectId, meeting.id, "protocol");
			window.open(url, "_blank", "noopener,noreferrer");
		} catch (error) {
			notifyError(error, t("protocol.downloadFailed"));
		}
	}

	if (!ready) return null;

	return (
		<section className="space-y-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<h2 className="flex items-center gap-2 text-sm font-semibold">
					<FileText className="size-4 text-primary" />
					{t("protocol.title")}
				</h2>
				<div className="flex items-center gap-2">
					<Button size="sm" variant="outline" onClick={() => void downloadProtocol()}>
						<Download className="size-3.5" />
						{t("protocol.download")}
					</Button>
					{canWrite && (
						<Button
							size="sm"
							onClick={() => saveMutation.mutate()}
							disabled={
								saveMutation.isPending ||
								protocolQuery.isLoading ||
								markdown === (protocolQuery.data ?? "")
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

			<Tabs defaultValue="protocol">
				<TabsList>
					<TabsTrigger value="protocol">{t("protocol.tab")}</TabsTrigger>
					<TabsTrigger value="transcript">{t("transcript.tab")}</TabsTrigger>
				</TabsList>
				<TabsContent value="protocol" className="pt-3">
					{protocolQuery.isLoading ? (
						<div className="flex justify-center py-10">
							<Spinner />
						</div>
					) : protocolQuery.isError ? (
						<p className="text-sm text-destructive">{t("protocol.loadFailed")}</p>
					) : (
						<div className="overflow-hidden rounded-xl border border-border/60">
							{canWrite && (
								<div className="flex items-center justify-between border-b border-border/60 bg-muted/20 px-3 py-2">
									<span className="text-xs text-muted-foreground">
										{t("protocol.markdownHint")}
									</span>
									<Button
										size="sm"
										variant="ghost"
										onClick={() => setPreview((value) => !value)}
									>
										{preview ? <Pencil className="size-3.5" /> : <Eye className="size-3.5" />}
										{t(preview ? "protocol.edit" : "protocol.preview")}
									</Button>
								</div>
							)}
							{canWrite && !preview ? (
								<Textarea
									value={markdown}
									onChange={(event) => setMarkdown(event.target.value)}
									className="min-h-80 resize-y rounded-none border-0 font-mono text-sm"
									aria-label={t("protocol.markdown")}
								/>
							) : (
								<div className="prose prose-sm dark:prose-invert max-w-none p-5">
									<ReactMarkdown remarkPlugins={[remarkGfm]}>{markdown}</ReactMarkdown>
								</div>
							)}
						</div>
					)}
				</TabsContent>
				<TabsContent value="transcript" className="pt-3">
					{transcriptQuery.isLoading ? (
						<div className="flex justify-center py-10">
							<Spinner />
						</div>
					) : transcriptQuery.isError ? (
						<p className="text-sm text-destructive">{t("transcript.loadFailed")}</p>
					) : (
						<div className="max-h-[28rem] space-y-3 overflow-y-auto rounded-xl border border-border/60 p-4">
							{transcriptQuery.data?.segments.map((segment, index) => (
								<div key={`${segment.start}-${index}`} className="flex gap-3 text-sm">
									<span className="shrink-0 font-mono text-xs text-muted-foreground">
										{formatTimestamp(segment.start)}
									</span>
									<p>{segment.text}</p>
								</div>
							))}
							{transcriptQuery.data?.segments.length === 0 && (
								<p className="whitespace-pre-wrap text-sm">
									{transcriptQuery.data.text}
								</p>
							)}
						</div>
					)}
				</TabsContent>
			</Tabs>
		</section>
	);
}
