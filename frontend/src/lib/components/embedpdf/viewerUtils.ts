import { PdfActionType, type PdfBookmarkObject, type PdfLinkTarget } from '@embedpdf/models';

export const PDF_BUFFER_PAGES = 5;
export const PDF_TILING_ZOOM_THRESHOLD = 2.0;

export type PdfLeftPanel = 'none' | 'thumbnails' | 'outline' | 'search' | 'bookmarks';

export interface PdfUserBookmark {
	id: number;
	cfi: string;
	label: string;
	created_at: number;
}

export interface FlattenedPdfBookmark {
	id: string;
	title: string;
	pageNumber: number | null;
	depth: number;
}

export function pdfBookmarkKey(pageNumber: number): string {
	return `pdf:page:${Math.max(1, Math.floor(pageNumber || 1))}`;
}

export function parsePdfBookmarkPage(cfi: string): number | null {
	if (!cfi) return null;
	const match = /^pdf:page:(\d+)$/.exec(cfi.trim());
	if (!match) return null;
	const page = Number.parseInt(match[1], 10);
	return Number.isFinite(page) && page >= 1 ? page : null;
}

export function findOutlineTitleForPage(
	outline: FlattenedPdfBookmark[],
	pageNumber: number
): string {
	if (!Array.isArray(outline) || outline.length === 0 || pageNumber < 1) return '';
	let matched = '';
	for (const item of outline) {
		if (item.pageNumber !== null && item.pageNumber <= pageNumber) {
			matched = item.title;
		}
	}
	return matched;
}

export function shouldEnableTilingOverlay(scale: number): boolean {
	return Number.isFinite(scale) && scale > PDF_TILING_ZOOM_THRESHOLD;
}

export function getBaseRenderLayerScale(scale: number): number | undefined {
	if (shouldEnableTilingOverlay(scale)) {
		return PDF_TILING_ZOOM_THRESHOLD;
	}
	return undefined;
}

export function resolveBookmarkPageNumber(target?: PdfLinkTarget): number | null {
	if (!target) return null;
	if (target.type === 'destination') {
		const idx = target.destination?.pageIndex;
		return typeof idx === 'number' && Number.isFinite(idx) && idx >= 0 ? idx + 1 : null;
	}
	if (target.type === 'action' && target.action?.type === PdfActionType.Goto) {
		const idx = target.action.destination?.pageIndex;
		return typeof idx === 'number' && Number.isFinite(idx) && idx >= 0 ? idx + 1 : null;
	}
	return null;
}

export function flattenPdfBookmarks(
	bookmarks: PdfBookmarkObject[] | undefined | null,
	depth = 0,
	prefix = 'bm'
): FlattenedPdfBookmark[] {
	if (!Array.isArray(bookmarks) || bookmarks.length === 0) return [];
	const out: FlattenedPdfBookmark[] = [];
	bookmarks.forEach((item, index) => {
		const id = `${prefix}-${index}`;
		const title = (item.title || '').trim();
		if (title) {
			out.push({
				id,
				title,
				pageNumber: resolveBookmarkPageNumber(item.target),
				depth
			});
		}
		if (item.children && item.children.length > 0) {
			out.push(...flattenPdfBookmarks(item.children, depth + 1, id));
		}
	});
	return out;
}
