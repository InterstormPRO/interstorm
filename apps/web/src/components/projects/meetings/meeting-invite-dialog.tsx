import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Copy, Link2, UserPlus, Video } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { useMemberSearch } from "@/hooks/use-member-search";
import { copyToClipboard } from "@/lib/clipboard";
import {
	createMeetingInvite,
	type MeetingInvite,
	type MeetingInviteKind,
	meetingQueryKeys,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

export function MeetingInviteDialog({
	projectId,
	meetingId,
	open,
	onOpenChange,
}: {
	projectId: string;
	meetingId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("meetings");
	const queryClient = useQueryClient();
	const [kind, setKind] = useState<MeetingInviteKind>("member");
	const [memberId, setMemberId] = useState("");
	const [guestName, setGuestName] = useState("");
	const [guestEmail, setGuestEmail] = useState("");
	const [label, setLabel] = useState("");
	const [maxUses, setMaxUses] = useState("20");
	const [createdLink, setCreatedLink] = useState<MeetingInvite | null>(null);
	const [copied, setCopied] = useState(false);
	const memberSearch = useMemberSearch(projectId, open && kind === "member", {
		memberType: "human",
	});
	const maxUsesCount = Number.parseInt(maxUses, 10);
	const maxUsesValid =
		Number.isFinite(maxUsesCount) && maxUsesCount >= 1 && maxUsesCount <= 500;

	useEffect(() => {
		if (!open) {
			setKind("member");
			setMemberId("");
			setGuestName("");
			setGuestEmail("");
			setLabel("");
			setMaxUses("20");
			setCreatedLink(null);
			setCopied(false);
		}
	}, [open]);

	const inviteMutation = useMutation({
		mutationFn: () =>
			createMeetingInvite(projectId, meetingId, {
				kind,
				...(kind === "member"
					? { member_id: memberId }
					: kind === "guest"
						? {
								guest_name: guestName.trim(),
								guest_email: guestEmail.trim(),
							}
						: { label: label.trim(), max_uses: maxUsesCount }),
			}),
		onSuccess: (invite) => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meetingId),
			});
			if (invite.kind === "member") {
				onOpenChange(false);
			} else {
				setCreatedLink(invite);
			}
		},
		onError: (error) => notifyError(error, t("invites.createFailed")),
	});

	const guestUrl = createdLink?.token
		? `${window.location.origin}/meet/${encodeURIComponent(createdLink.token)}`
		: "";
	const canSubmit =
		kind === "member"
			? !!memberId
			: kind === "guest"
				? !!guestName.trim() && guestName.trim().length <= 120
				: maxUsesValid;

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						{kind === "member" ? (
							<UserPlus className="size-4 text-primary" />
						) : (
							<Link2 className="size-4 text-primary" />
						)}
						{t("invites.title")}
					</DialogTitle>
					<DialogDescription>{t("invites.description")}</DialogDescription>
				</DialogHeader>

				{createdLink ? (
					<div className="space-y-3 rounded-xl border border-border/60 bg-muted/20 p-4">
						<div className="flex items-start gap-2 text-sm">
							<Video className="mt-0.5 size-4 shrink-0 text-primary" />
							<p>{t("invites.guestLinkReady")}</p>
						</div>
						<Input
							readOnly
							value={guestUrl}
							onFocus={(e) => e.target.select()}
						/>
						{createdLink.kind === "guest_link" ? (
							<p className="text-xs text-muted-foreground">
								{t("invites.sharedLinkReady", {
									uses: createdLink.max_uses ?? 0,
								})}
							</p>
						) : null}
						<Button
							className="w-full gap-2"
							onClick={() => {
								void copyToClipboard(guestUrl).then((ok) => {
									if (ok) setCopied(true);
								});
							}}
						>
							<Copy className="size-4" />
							{t(copied ? "invites.copied" : "invites.copyLink")}
						</Button>
						<p className="text-xs text-muted-foreground">
							{t("invites.linkShownOnce")}
						</p>
					</div>
				) : (
					<div className="space-y-4">
						<div className="space-y-1.5">
							<Label>{t("invites.kind")}</Label>
							<Select
								value={kind}
								onValueChange={(value) => {
									if (value) setKind(value as MeetingInviteKind);
								}}
							>
								<SelectTrigger className="w-full">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="member">{t("invites.member")}</SelectItem>
									<SelectItem value="guest">{t("invites.guest")}</SelectItem>
									<SelectItem value="guest_link">
										{t("invites.guestLink")}
									</SelectItem>
								</SelectContent>
							</Select>
						</div>

						{kind === "member" ? (
							<div className="space-y-1.5">
								<Label>{t("invites.member")}</Label>
								<Select
									value={memberId}
									onValueChange={(value) => setMemberId(value ?? "")}
								>
									<SelectTrigger className="w-full">
										<SelectValue placeholder={t("invites.selectMember")} />
									</SelectTrigger>
									<SelectContent>
										{memberSearch.members.map((member) => (
											<SelectItem key={member.id} value={member.id}>
												{member.full_name || member.username}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
								<Input
									value={memberSearch.query}
									onChange={(event) =>
										memberSearch.onQueryChange(event.target.value)
									}
									placeholder={t("invites.searchMembers")}
								/>
								{memberSearch.hasMore && (
									<Button
										type="button"
										size="sm"
										variant="ghost"
										disabled={memberSearch.isLoadingMore}
										onClick={memberSearch.onLoadMore}
									>
										{t("common.loadMore")}
									</Button>
								)}
							</div>
						) : kind === "guest" ? (
							<>
								<div className="space-y-1.5">
									<Label htmlFor="guest-name">{t("invites.guestName")}</Label>
									<Input
										id="guest-name"
										autoFocus
										maxLength={120}
										value={guestName}
										onChange={(event) => setGuestName(event.target.value)}
									/>
								</div>
								<div className="space-y-1.5">
									<Label htmlFor="guest-email">{t("invites.guestEmail")}</Label>
									<Input
										id="guest-email"
										type="email"
										value={guestEmail}
										onChange={(event) => setGuestEmail(event.target.value)}
										placeholder={t("invites.guestEmailHint")}
									/>
								</div>
								<p className="text-xs text-muted-foreground">
									{t("invites.noEmail")}
								</p>
							</>
						) : (
							<>
								<div className="space-y-1.5">
									<Label htmlFor="link-label">{t("invites.label")}</Label>
									<Input
										autoFocus
										id="link-label"
										maxLength={120}
										value={label}
										onChange={(event) => setLabel(event.target.value)}
										placeholder={t("invites.labelPlaceholder")}
									/>
								</div>
								<div className="space-y-1.5">
									<Label htmlFor="link-max-uses">{t("invites.maxUses")}</Label>
									<Input
										id="link-max-uses"
										type="number"
										min={1}
										max={500}
										value={maxUses}
										onChange={(event) => setMaxUses(event.target.value)}
									/>
									<p className="text-xs text-muted-foreground">
										{t("invites.maxUsesHint")}
									</p>
								</div>
								<p className="text-xs text-muted-foreground">
									{t("invites.guestLinkHint")}
								</p>
							</>
						)}
					</div>
				)}

				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("common.close")}
					</Button>
					{!createdLink && (
						<Button
							disabled={!canSubmit || inviteMutation.isPending}
							onClick={() => inviteMutation.mutate()}
						>
							{inviteMutation.isPending ? <Spinner className="size-4" /> : null}
							{t("invites.create")}
						</Button>
					)}
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
