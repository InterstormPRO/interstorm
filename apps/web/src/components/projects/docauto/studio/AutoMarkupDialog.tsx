import { Loader2, WandSparkles } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import type {
	DocautoField,
	DocautoMarkupSuggestion,
	DocautoMarkupSuggestions,
} from "@/lib/docauto-api";

interface AutoMarkupDialogProps {
	open: boolean;
	fields: DocautoField[];
	result: DocautoMarkupSuggestions | null;
	loading: boolean;
	applying: boolean;
	onOpenChange: (open: boolean) => void;
	onApply: (fieldKeys: string[]) => void;
}

/**
 * The preview of an automatic markup, before anything is written.
 *
 * The server only returns places it is sure about, so the dialog's job is not
 * to argue with the guess but to let the user uncheck the one they don't like.
 * Everything starts selected; the snippet next to each row is what the guess
 * points at in the template, which is the only reason to trust it.
 */
export function AutoMarkupDialog({
	open,
	fields,
	result,
	loading,
	applying,
	onOpenChange,
	onApply,
}: AutoMarkupDialogProps) {
	const { t } = useTranslation("projects");
	const [skipped, setSkipped] = useState<string[]>([]);

	const suggestions = result?.suggestions ?? [];

	useEffect(() => {
		if (open) setSkipped([]);
	}, [open]);

	const labels = useMemo(() => {
		const map = new Map<string, string>();
		for (const field of fields) {
			map.set(field.key, field.label?.trim() || field.key);
		}
		return map;
	}, [fields]);

	const picked = suggestions.filter((s) => !skipped.includes(s.field_key));
	const placed = result?.placed.length ?? 0;

	const toggle = (fieldKey: string) => {
		setSkipped((prev) =>
			prev.includes(fieldKey)
				? prev.filter((key) => key !== fieldKey)
				: [...prev, fieldKey],
		);
	};

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-h-[85vh] sm:max-w-2xl">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<WandSparkles className="size-4" />
						{t("settings.docauto.studio.auto.title")}
					</DialogTitle>
					<DialogDescription>
						{t("settings.docauto.studio.auto.none")}
					</DialogDescription>
				</DialogHeader>

				{loading ? (
					<div className="flex items-center gap-2 py-8 text-sm text-muted-foreground">
						<Loader2 className="size-4 animate-spin" />
						{t("settings.docauto.studio.auto.loading")}
					</div>
				) : result ? (
					<div className="flex min-h-0 flex-col gap-2">
						<p className="text-[11px] text-muted-foreground">
							{t("settings.docauto.studio.auto.summary", {
								found: suggestions.length,
								total: fields.length,
								placed,
							})}
						</p>
						{suggestions.length === 0 ? (
							<p className="py-4 text-sm text-muted-foreground">
								{fields.length > 0 && placed === fields.length
									? t("settings.docauto.studio.auto.allPlaced")
									: placed === 0
										? t("settings.docauto.studio.auto.empty")
										: t("settings.docauto.studio.auto.none")}
							</p>
						) : (
							<ScrollArea className="min-h-0 flex-1">
								<div className="flex flex-col gap-1 pr-2">
									{suggestions.map((suggestion) => (
										<SuggestionRow
											key={suggestion.field_key}
											suggestion={suggestion}
											label={
												labels.get(suggestion.field_key) ?? suggestion.field_key
											}
											checked={!skipped.includes(suggestion.field_key)}
											disabled={applying}
											onToggle={() => toggle(suggestion.field_key)}
										/>
									))}
								</div>
							</ScrollArea>
						)}
						{(result?.unresolved.length ?? 0) > 0 ? (
							<p className="text-[11px] text-muted-foreground">
								<span className="font-medium">
									{t("settings.docauto.studio.auto.unresolved")}
								</span>{" "}
								{result?.unresolved
									.map((key) => labels.get(key) ?? key)
									.join(", ")}
							</p>
						) : null}
					</div>
				) : null}

				<DialogFooter>
					<Button
						variant="outline"
						onClick={() => onOpenChange(false)}
						disabled={applying}
					>
						{t("settings.docauto.studio.auto.cancel")}
					</Button>
					<Button
						disabled={loading || applying || picked.length === 0}
						onClick={() =>
							onApply(picked.map((suggestion) => suggestion.field_key))
						}
					>
						{applying ? <Loader2 className="size-3.5 animate-spin" /> : null}
						{t("settings.docauto.studio.auto.apply", {
							picked: picked.length,
						})}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

/** One guess: what it is for, where it lands, and why the system thinks so. */
function SuggestionRow({
	suggestion,
	label,
	checked,
	disabled,
	onToggle,
}: {
	suggestion: DocautoMarkupSuggestion;
	label: string;
	checked: boolean;
	disabled: boolean;
	onToggle: () => void;
}) {
	const { t } = useTranslation("projects");

	return (
		<label className="flex cursor-pointer items-start gap-2 rounded-lg border p-2 text-xs hover:bg-muted/40">
			<Checkbox
				checked={checked}
				disabled={disabled}
				onCheckedChange={onToggle}
			/>
			<span className="min-w-0 flex-1">
				<span className="flex flex-wrap items-center gap-1.5">
					<span className="font-medium">{label}</span>
					{label !== suggestion.field_key ? (
						<span className="font-mono text-[10px] text-muted-foreground">
							{suggestion.field_key}
						</span>
					) : null}
					<Badge variant="outline" className="text-[9px]">
						{t(`settings.docauto.studio.auto.reasons.${suggestion.reason}`)}
					</Badge>
				</span>
				{suggestion.snippet ? (
					<span className="mt-1 block truncate font-mono text-[11px] text-muted-foreground">
						{suggestion.snippet}
					</span>
				) : null}
				<span className="mt-0.5 block truncate font-mono text-[10px] text-muted-foreground/70">
					{suggestion.path ?? suggestion.block_id}
					{suggestion.repeat
						? ` · ${t("settings.docauto.studio.auto.repeat", {
								group: suggestion.repeat,
							})}`
						: null}
				</span>
			</span>
		</label>
	);
}
