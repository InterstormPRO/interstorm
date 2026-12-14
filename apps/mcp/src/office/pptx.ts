import pptxgenModule from "pptxgenjs";
import { normaliseHexColor } from "./names.js";

/**
 * pptxgenjs ships a CommonJS-flavoured .d.ts while resolving to its ESM build
 * under module: Node16, so TypeScript binds the default import to the module
 * object instead of the class ("Cannot use namespace as a type"). The runtime
 * value is the class in both builds — dist/pptxgen.es.js exports it as the
 * default and dist/pptxgen.cjs.js assigns it to module.exports — so the cast
 * below restores the constructor, and the small surface this module uses is
 * typed locally.
 */
type TextBoxOptions = {
	x?: number;
	y?: number;
	w?: number;
	h?: number;
	fontSize?: number;
	bold?: boolean;
	color?: string;
	align?: "left" | "center" | "right";
	valign?: "top" | "middle" | "bottom";
	bullet?: boolean | { code: string };
	breakLine?: boolean;
	paraSpaceAfter?: number;
	lineSpacingMultiple?: number;
};

type TextRun = { text: string; options?: TextBoxOptions };

type SlideHandle = {
	background?: { color: string };
	addText(text: string | TextRun[], options?: TextBoxOptions): void;
	addNotes(notes: string): void;
	addShape(
		shape: "rect",
		options: {
			x: number;
			y: number;
			w: number;
			h: number;
			fill?: { color: string };
		},
	): void;
};

type Presentation = {
	layout: string;
	author: string;
	company: string;
	title: string;
	theme: { headFontFace?: string; bodyFontFace?: string };
	addSlide(): SlideHandle;
	write(options: { outputType: "nodebuffer" }): Promise<Buffer | ArrayBuffer>;
};

const PptxGenJS = pptxgenModule as unknown as new () => Presentation;

export type SlideLayout = "bullets" | "section";

export type PresentationSlide = {
	title?: string;
	bullets?: string[];
	notes?: string;
	layout?: SlideLayout;
};

export const MAX_SLIDES = 60;
export const MAX_BULLETS_PER_SLIDE = 12;

const DEFAULT_ACCENT = "2563EB";
const BODY_COLOR = "1D2939";

/** Rejects slide decks pptxgenjs cannot lay out; messages address the model. */
export function assertPresentationSlides(slides: PresentationSlide[]): void {
	if (slides.length === 0) {
		throw new Error("slides is empty: pass at least one slide");
	}
	if (slides.length > MAX_SLIDES) {
		throw new Error(
			`slides has ${slides.length} entries, the limit is ${MAX_SLIDES}: split the deck into several files`,
		);
	}
	slides.forEach((slide, index) => {
		const at = `slides[${index}]`;
		const hasTitle = Boolean(slide.title?.trim());
		const bullets = slide.bullets?.filter((bullet) => bullet.trim()) ?? [];
		if (!hasTitle && bullets.length === 0 && !slide.notes?.trim()) {
			throw new Error(
				`${at} is empty: give it a title, some bullets or speaker notes`,
			);
		}
		if (bullets.length > MAX_BULLETS_PER_SLIDE) {
			throw new Error(
				`${at}.bullets has ${bullets.length} items, the limit is ${MAX_BULLETS_PER_SLIDE}: move the rest to a second slide`,
			);
		}
		if (
			slide.layout &&
			slide.layout !== "bullets" &&
			slide.layout !== "section"
		) {
			throw new Error(`${at}.layout must be "bullets" or "section"`);
		}
		if (slide.layout === "section" && !hasTitle) {
			throw new Error(
				`${at}.layout is "section" but there is no title to show`,
			);
		}
	});
}

/** Renders the slide model into a 16:9 .pptx deck. */
export async function renderPptx(input: {
	title?: string;
	subtitle?: string;
	accentColor?: string;
	slides: PresentationSlide[];
}): Promise<Buffer> {
	const accent = normaliseHexColor(input.accentColor) ?? DEFAULT_ACCENT;
	const pptx = new PptxGenJS();
	pptx.layout = "LAYOUT_16x9";
	pptx.author = "Interstorm PRO";
	pptx.company = "Interstorm PRO";
	pptx.title = input.title ?? "Interstorm PRO presentation";
	pptx.theme = { headFontFace: "Calibri", bodyFontFace: "Calibri" };

	if (input.title || input.subtitle) {
		addCover(pptx, accent, input.title, input.subtitle);
	}
	for (const slide of input.slides) {
		if (slide.layout === "section") {
			addSection(pptx, accent, slide);
		} else {
			addBullets(pptx, accent, slide);
		}
	}

	const data = await pptx.write({ outputType: "nodebuffer" });
	return Buffer.isBuffer(data) ? data : Buffer.from(data);
}

function addCover(
	pptx: Presentation,
	accent: string,
	title: string | undefined,
	subtitle: string | undefined,
): void {
	const slide = pptx.addSlide();
	slide.background = { color: accent };
	if (title) {
		slide.addText(title, {
			x: 0.7,
			y: 1.9,
			w: 8.6,
			h: 1.6,
			fontSize: 34,
			bold: true,
			color: "FFFFFF",
			align: "left",
			valign: "bottom",
		});
	}
	if (subtitle) {
		slide.addText(subtitle, {
			x: 0.7,
			y: 3.4,
			w: 8.6,
			h: 0.9,
			fontSize: 16,
			color: "FFFFFF",
			align: "left",
		});
	}
}

function addSection(
	pptx: Presentation,
	accent: string,
	slide: PresentationSlide,
): void {
	const section = pptx.addSlide();
	section.background = { color: accent };
	section.addText(slide.title ?? "", {
		x: 0.7,
		y: 2.0,
		w: 8.6,
		h: 1.6,
		fontSize: 30,
		bold: true,
		color: "FFFFFF",
		align: "left",
		valign: "middle",
	});
	if (slide.notes) section.addNotes(slide.notes);
}

function addBullets(
	pptx: Presentation,
	accent: string,
	slide: PresentationSlide,
): void {
	const page = pptx.addSlide();
	if (slide.title) {
		page.addText(slide.title, {
			x: 0.6,
			y: 0.4,
			w: 8.8,
			h: 0.9,
			fontSize: 24,
			bold: true,
			color: BODY_COLOR,
			align: "left",
			valign: "middle",
		});
		page.addShape("rect", {
			x: 0.6,
			y: 1.32,
			w: 1.2,
			h: 0.06,
			fill: { color: accent },
		});
	}
	const bullets = (slide.bullets ?? []).filter((bullet) => bullet.trim());
	if (bullets.length > 0) {
		// One text box for the whole list keeps the bullet indents aligned;
		// fontSize steps down so a dense slide still fits the frame.
		page.addText(
			bullets.map((bullet) => ({
				text: bullet,
				options: { bullet: true, breakLine: true },
			})),
			{
				x: 0.6,
				y: slide.title ? 1.55 : 0.5,
				w: 8.8,
				h: slide.title ? 3.6 : 4.6,
				fontSize: bulletFontSize(bullets.length),
				color: BODY_COLOR,
				align: "left",
				valign: "top",
				paraSpaceAfter: 8,
				lineSpacingMultiple: 1.1,
			},
		);
	}
	if (slide.notes) page.addNotes(slide.notes);
}

function bulletFontSize(count: number): number {
	if (count <= 4) return 20;
	if (count <= 7) return 18;
	return 16;
}
