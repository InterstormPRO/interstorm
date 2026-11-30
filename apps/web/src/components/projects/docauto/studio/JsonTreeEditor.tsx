import { CornerDownRight } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import type { DocautoField } from "@/lib/docauto-api";
import { collectJsonPaths, unboundJsonPaths } from "@/lib/docauto-json";

interface JsonTreeEditorProps {
	/** The uploaded structure a json form's output repeats. */
	jsonTemplate: unknown;
	fields: DocautoField[];
	activeFieldKey: string | null;
	busy: boolean;
	onBind: (fieldKey: string, path: string) => void;
}

/**
 * A json form's template as the tree of paths a field can be bound to.
 *
 * The uploaded JSON is the output's structure and order: the filler walks it and
 * writes each value at the path its field names. So the editor does not draw a
 * document — it lists the paths, says which field already owns each one, and
 * binds the active field to the path the user clicks.
 */
export function JsonTreeEditor({
	jsonTemplate,
	fields,
	activeFieldKey,
	busy,
	onBind,
}: JsonTreeEditorProps) {
	const { t } = useTranslation("projects");
	const paths = useMemo(() => collectJsonPaths(jsonTemplate), [jsonTemplate]);
	const byPath = useMemo(() => {
		const map = new Map<string, DocautoField>();
		for (const field of fields) {
			if (field.path) map.set(field.path, field);
		}
		return map;
	}, [fields]);
	const unbound = unboundJsonPaths(paths, [...byPath.keys()]);
	const active = fields.find((field) => field.key === activeFieldKey) ?? null;

	if (paths.length === 0) {
		return (
			<div className="flex h-full items-center justify-center p-6 text-center text-sm text-muted-foreground">
				{t("settings.docauto.studio.json.empty")}
			</div>
		);
	}

	return (
		<div className="flex h-full min-h-0 flex-col">
			<div className="flex items-center justify-between border-b px-3 py-2">
				<p className="text-xs text-muted-foreground">
					{t("settings.docauto.studio.json.available", {
						count: paths.length,
						unbound: unbound.length,
					})}
				</p>
				{active ? (
					<Badge variant="outline" className="font-mono text-[10px]">
						{active.label || active.key}
					</Badge>
				) : null}
			</div>
			<div className="min-h-0 flex-1 overflow-auto">
				<ul className="divide-y">
					{paths.map((leaf) => {
						const owner = byPath.get(leaf.path);
						const mine = active?.path === leaf.path;
						return (
							<li key={leaf.path}>
								<button
									type="button"
									disabled={busy || !active}
									onClick={() => active && onBind(active.key, leaf.path)}
									className={`flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors disabled:cursor-default ${
										mine
											? "bg-primary/10"
											: owner
												? "bg-emerald-500/5"
												: active
													? "hover:bg-muted/60"
													: ""
									}`}
									style={{ paddingLeft: 12 + leaf.depth * 12 }}
								>
									<CornerDownRight className="size-3 shrink-0 text-muted-foreground/50" />
									<span className="truncate font-mono text-[11px]">
										{leaf.path}
									</span>
									<Badge variant="outline" className="shrink-0 text-[9px]">
										{leaf.kind}
									</Badge>
									{leaf.repeat ? (
										<Badge
											variant="secondary"
											className="shrink-0 text-[9px]"
											title={t("settings.docauto.studio.tree.repeats", {
												group: leaf.repeat,
											})}
										>
											{leaf.repeat}
										</Badge>
									) : null}
									<span className="ml-auto shrink-0 truncate text-[10px] text-muted-foreground">
										{owner ? owner.label || owner.key : ""}
									</span>
								</button>
							</li>
						);
					})}
				</ul>
			</div>
		</div>
	);
}
