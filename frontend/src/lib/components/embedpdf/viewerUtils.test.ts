import { describe, expect, it } from 'vitest';
import { PdfActionType, PdfZoomMode, type PdfBookmarkObject } from '@embedpdf/models';
import {
	PDF_TILING_ZOOM_THRESHOLD,
	flattenPdfBookmarks,
	getBaseRenderLayerScale,
	resolveBookmarkPageNumber,
	shouldEnableTilingOverlay
} from './viewerUtils';

describe('PDF rendering scale thresholds', () => {
	it('renders full-resolution buffered pages without tiling at normal zoom levels', () => {
		expect(shouldEnableTilingOverlay(0.75)).toBe(false);
		expect(shouldEnableTilingOverlay(1.0)).toBe(false);
		expect(shouldEnableTilingOverlay(1.5)).toBe(false);
		expect(shouldEnableTilingOverlay(PDF_TILING_ZOOM_THRESHOLD)).toBe(false);
		expect(getBaseRenderLayerScale(1.25)).toBeUndefined();
	});

	it('enables tiling overlay above threshold while keeping a crisp base layer', () => {
		expect(shouldEnableTilingOverlay(2.25)).toBe(true);
		expect(shouldEnableTilingOverlay(4.0)).toBe(true);
		expect(getBaseRenderLayerScale(3.0)).toBe(PDF_TILING_ZOOM_THRESHOLD);
	});
});

describe('PDF bookmark helpers', () => {
	it('resolves destination and GoTo action bookmark page numbers (1-based)', () => {
		expect(
			resolveBookmarkPageNumber({
				type: 'destination',
				destination: { pageIndex: 11, zoom: { mode: PdfZoomMode.FitPage }, view: [] }
			})
		).toBe(12);

		expect(
			resolveBookmarkPageNumber({
				type: 'action',
				action: {
					type: PdfActionType.Goto,
					destination: { pageIndex: 0, zoom: { mode: PdfZoomMode.FitPage }, view: [] }
				}
			})
		).toBe(1);

		expect(
			resolveBookmarkPageNumber({
				type: 'action',
				action: { type: PdfActionType.URI, uri: 'https://example.com' }
			})
		).toBeNull();
	});

	it('flattens nested bookmarks while preserving depth order', () => {
		const tree: PdfBookmarkObject[] = [
			{
				title: 'Chapter 1',
				target: {
					type: 'destination',
					destination: { pageIndex: 4, zoom: { mode: PdfZoomMode.FitPage }, view: [] }
				},
				children: [
					{
						title: 'Section 1.1',
						target: {
							type: 'destination',
							destination: { pageIndex: 6, zoom: { mode: PdfZoomMode.FitPage }, view: [] }
						}
					}
				]
			}
		];

		expect(flattenPdfBookmarks(tree)).toEqual([
			{ id: 'bm-0', title: 'Chapter 1', pageNumber: 5, depth: 0 },
			{ id: 'bm-0-0', title: 'Section 1.1', pageNumber: 7, depth: 1 }
		]);
	});
});
