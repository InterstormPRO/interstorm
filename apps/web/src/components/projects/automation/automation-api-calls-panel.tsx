import {
	queryOptions,
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	CheckCircle2,
	ChevronDown,
	ChevronRight,
	Circle,
	HelpCircle,
	XCircle,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
	API_CALL_RESET_NOTE_MAX,
	API_CALLS_PAGE_SIZE,
	type APICall,
	type APICallKind,
	type APICallStatus,
	getApiCallBody,
	listApiCalls,
	resetApiCall,
} from "@/lib/automation-api";
import { timeAgo } from "@/lib/time-ago";
import { cn } from "@/lib/utils";

interface AutomationApiCallsPanelProps {
	projectId: string;
	automationId: string;
	nodeLabel: (nodeId: string) => string;
	/** workflows:write — the same right that unblocks a stuck row, so an
	 * operator who cannot write never sees a button that would fail. */
	canReset: boolean;
	/** connections:read — the permission the answer itself is gated by, because
	 * a callee's reply carries whatever the credential was sent to fetch. */
	canReadBody: boolean;
}

const FILTER_NONE = "all";

const STATUS_ICON = {
	pending: Circle,
	sent: CheckCircle2,
	failed: XCircle,
	unknown: HelpCircle,
} as const;

const apiCallBodyQueryOptions = (
	projectId: string,
	automationId: string,
	callId: string,
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"automations",
			automationId,
			"api-calls",
			callId,
			"body",
		],
		queryFn: () => getApiCallBody(projectId, automationId, callId),
	});

/**
 * The outbound-call journal of one workflow.
 *
 * Metadata — host, path, key, outcome — is what workflows:read already sees and
 * is enough to answer "did it go out". The answer body stays behind the
 * connector permission and only exists for nodes that asked for it, so the
 * default view never pulls a single byte of callee data.
 */
export function AutomationApiCallsPanel({
	projectId,
	automationId,
	nodeLabel,
	canReset,
	canReadBody,
}: AutomationApiCallsPanelProps) {
	const { t } = useTranslation("projects");
	const [status, setStatus] = useState<string>(FILTER_NONE);
	const [kind, setKind] = useState<string>(FILTER_NONE);
	const queryClient = useQueryClient();

	const {
		data,
		isPending,
		isError,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery({
		queryKey: [
			"projects",
			projectId,
			"automations",
			automationId,
			"api-calls",
			{ status, kind },
		],
		initialPageParam: 1,
		queryFn: ({ pageParam }) =>
			listApiCalls(projectId, automationId, {
				status: status === FILTER_NONE ? undefined : (status as APICallStatus),
				kind: kind === FILTER_NONE ? undefined : (kind as APICallKind),
				page: pageParam,
			}),
		// The route answers a full page whenever more rows exist; it has no cursor.
		getNextPageParam: (lastPage, allPages) =>
			lastPage.length === API_CALLS_PAGE_SIZE ? allPages.length + 1 : undefined,
	});
	const calls = data?.pages.flat() ?? [];

	const reset = useMutation({
		mutationFn: ({ callId, reason }: { callId: string; reason: string }) =>
			resetApiCall(projectId, automationId, callId, reason),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: [
					"projects",
					projectId,
					"automations",
					automationId,
					"api-calls",
				],
			});
		},
	});

	if (isPending) {
		return (
			<div className="flex flex-1 items-center gap-2 p-6 text-sm text-muted-foreground">
				<Spinner />
				{t("automation.calls.loading")}
			</div>
		);
	}

	if (isError) {
		return (
			<div className="p-4">
				<InlineNotice tone="error">
					{t("automation.calls.loadFailed")}
				</InlineNotice>
			</div>
		);
	}

	return (
		<div className="flex min-h-0 flex-1 flex-col">
			<div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 p-3">
				<Select value={status} onValueChange={(v) => v && setStatus(v)}>
					<SelectTrigger
						aria-label={t("automation.calls.filterStatus")}
						className="h-7 w-36 text-xs"
					>
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						<SelectItem value={FILTER_NONE}>
							{t("automation.calls.filterAll")}
						</SelectItem>
						{(Object.keys(STATUS_ICON) as APICallStatus[]).map((s) => (
							<SelectItem key={s} value={s}>
								{t(`automation.calls.status.${s}`)}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
				<Select value={kind} onValueChange={(v) => v && setKind(v)}>
					<SelectTrigger
						aria-label={t("automation.calls.filterKind")}
						className="h-7 w-40 text-xs"
					>
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						<SelectItem value={FILTER_NONE}>
							{t("automation.calls.filterAll")}
						</SelectItem>
						<SelectItem value="call_api">
							{t("automation.calls.kind.call_api")}
						</SelectItem>
						<SelectItem value="docauto_send">
							{t("automation.calls.kind.docauto_send")}
						</SelectItem>
					</SelectContent>
				</Select>
			</div>

			{calls.length === 0 ? (
				<div className="flex flex-1 items-center justify-center p-10 text-sm text-muted-foreground">
					{t("automation.calls.empty")}
				</div>
			) : (
				<div className="flex-1 space-y-2 overflow-y-auto p-4">
					{calls.map((call) => (
						<CallRow
							key={call.id}
							call={call}
							nodeLabel={nodeLabel}
							canReset={canReset}
							canReadBody={canReadBody}
							projectId={projectId}
							automationId={automationId}
							onReset={(reason) => reset.mutate({ callId: call.id, reason })}
							resetPending={reset.isPending}
							resetError={
								reset.isError && reset.variables?.callId === call.id
									? t("automation.calls.resetFailed")
									: null
							}
						/>
					))}
					<LoadMoreSentinel
						hasMore={!!hasNextPage}
						isLoadingMore={isFetchingNextPage}
						onLoadMore={() => void fetchNextPage()}
					/>
				</div>
			)}
		</div>
	);
}

function CallRow({
	call,
	nodeLabel,
	canReset,
	canReadBody,
	projectId,
	automationId,
	onReset,
	resetPending,
	resetError,
}: {
	call: APICall;
	nodeLabel: (nodeId: string) => string;
	canReset: boolean;
	canReadBody: boolean;
	projectId: string;
	automationId: string;
	onReset: (reason: string) => void;
	resetPending: boolean;
	resetError: string | null;
}) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const [expanded, setExpanded] = useState(false);
	const [confirming, setConfirming] = useState(false);
	const [reason, setReason] = useState("");
	const Icon = STATUS_ICON[call.status];

	return (
		<div className="overflow-hidden rounded-lg border border-border/60 bg-card">
			<button
				type="button"
				onClick={() => setExpanded((v) => !v)}
				className="flex w-full items-center gap-2 px-3 py-2.5 text-left hover:bg-muted/40"
			>
				{expanded ? (
					<ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
				) : (
					<ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
				)}
				<Icon
					className={cn(
						"size-3.5 shrink-0",
						call.status === "sent" && "text-success",
						call.status === "failed" && "text-destructive",
						call.status === "unknown" && "text-warning",
						call.status === "pending" && "text-muted-foreground",
					)}
				/>
				<span className="text-xs font-medium">
					{t(`automation.calls.status.${call.status}`)}
				</span>
				<span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">
					{call.method} {call.host}
					{call.path}
				</span>
				<span className="hidden shrink-0 text-[10px] text-muted-foreground sm:inline">
					{timeAgo(call.updated_at, tCommon)}
				</span>
			</button>

			{expanded ? (
				<div className="space-y-2 border-t border-border/60 px-3 py-2.5">
					<div className="flex flex-wrap items-center gap-2 text-xs">
						<Badge variant="outline">
							{t(`automation.calls.kind.${call.kind}`)}
						</Badge>
						<span className="text-muted-foreground">
							{nodeLabel(call.node_id)}
						</span>
						<span className="text-muted-foreground">
							{t("automation.calls.attempts", { count: call.attempts })}
						</span>
						{call.duplicates > 0 ? (
							<span className="text-muted-foreground">
								{t("automation.calls.duplicates", {
									count: call.duplicates,
								})}
							</span>
						) : null}
						{call.response_status !== null ? (
							<span className="font-mono text-muted-foreground">
								{call.response_status}
							</span>
						) : null}
					</div>

					{/* The key is shown in full: it is a business identifier, and an
					    operator deciding to release a row has to see which case it is. */}
					<p className="break-all font-mono text-[11px] text-muted-foreground">
						{t("automation.calls.keyLabel")}: {call.dedup_key}
					</p>

					{call.last_error ? (
						<p className="break-words text-xs text-destructive">
							{call.last_error}
						</p>
					) : null}

					{canReadBody && call.has_body ? (
						<CallBody
							projectId={projectId}
							automationId={automationId}
							call={call}
						/>
					) : null}

					{canReset && call.status === "unknown" ? (
						<div className="flex flex-wrap items-center gap-2 pt-1">
							{confirming ? (
								<>
									<Input
										value={reason}
										maxLength={API_CALL_RESET_NOTE_MAX}
										placeholder={t("automation.calls.resetReasonPlaceholder")}
										onChange={(e) => setReason(e.target.value)}
										className="h-7 max-w-64 flex-1 text-xs"
									/>
									<Button
										size="sm"
										className="h-7 text-xs"
										disabled={resetPending}
										onClick={() => {
											onReset(reason.trim());
											setConfirming(false);
											setReason("");
										}}
									>
										{t("automation.calls.resetConfirm")}
									</Button>
									<Button
										variant="outline"
										size="sm"
										className="h-7 text-xs"
										onClick={() => setConfirming(false)}
									>
										{tCommon("common.dismiss")}
									</Button>
								</>
							) : (
								<Button
									variant="outline"
									size="sm"
									className="h-7 gap-1 text-xs"
									onClick={() => setConfirming(true)}
								>
									{t("automation.calls.reset")}
								</Button>
							)}
							{resetError ? (
								<span className="text-xs text-destructive">{resetError}</span>
							) : null}
						</div>
					) : null}
				</div>
			) : null}
		</div>
	);
}

/** The callee's answer, fetched only once the operator opens it — the list
 * itself never carries a body. */
function CallBody({
	projectId,
	automationId,
	call,
}: {
	projectId: string;
	automationId: string;
	call: APICall;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const body = useQuery({
		...apiCallBodyQueryOptions(projectId, automationId, call.id),
		enabled: open,
	});

	return (
		<div className="space-y-1.5">
			<Button
				variant="outline"
				size="sm"
				className="h-7 gap-1 text-xs"
				onClick={() => setOpen((v) => !v)}
			>
				{open ? t("automation.calls.hideBody") : t("automation.calls.showBody")}
			</Button>
			{open && body.isPending ? <Spinner className="size-3.5" /> : null}
			{open && body.isError ? (
				<p className="text-xs text-destructive">
					{t("automation.calls.bodyFailed")}
				</p>
			) : null}
			{open && body.data ? (
				body.data.response_body ? (
					<pre className="max-h-56 overflow-auto rounded-md bg-muted/50 p-2 font-mono text-[11px] whitespace-pre-wrap break-all">
						{body.data.response_body}
					</pre>
				) : (
					<p className="text-xs text-muted-foreground">
						{t("automation.calls.bodyEmpty")}
					</p>
				)
			) : null}
		</div>
	);
}
