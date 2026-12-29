import { describe, expect, it } from 'vitest';
import { buildEmbedPdfViewModeCss } from './chromePatch';
import { embedPdfSelectors } from './constants';

describe('buildEmbedPdfViewModeCss', () => {
	it('builds light mode without page color inversion', () => {
		const result = buildEmbedPdfViewModeCss('light');
		expect(result.viewportBg).toBe('#e5e7eb');
		expect(result.pageFilter).toBe('none');
		expect(result.css).toContain('background-color: #e5e7eb !important;');
		expect(result.css).toContain('filter: none !important;');
	});

	it('builds dark mode with inverted soft-dark canvas filter', () => {
		const result = buildEmbedPdfViewModeCss('dark');
		expect(result.viewportBg).toBe('#1a1a1a');
		expect(result.pageFilter).toBe('invert(0.88) hue-rotate(180deg)');
		expect(result.css).toContain('background-color: #1a1a1a !important;');
		expect(result.css).toContain('filter: invert(0.88) hue-rotate(180deg) !important;');
	});

	it('builds trueDark mode with pure black background and high-contrast invert', () => {
		const result = buildEmbedPdfViewModeCss('trueDark');
		expect(result.viewportBg).toBe('#000000');
		expect(result.pageFilter).toBe('invert(1) hue-rotate(180deg) contrast(1.05)');
		expect(result.css).toContain('background-color: #000000 !important;');
		expect(result.css).toContain('filter: invert(1) hue-rotate(180deg) contrast(1.05) !important;');
	});

	it('overlays EmbedPDF sidebars above document content instead of shifting pages', () => {
		const result = buildEmbedPdfViewModeCss('dark');
		expect(result.css).toContain('#document-content {\n\t\t\tposition: relative !important;');
		expect(result.css).toContain('#document-content > [data-sidebar-id]');
		expect(result.css).toContain('position: absolute !important;');
		expect(result.css).toContain('top: var(--reader-top-bar-height, 64px) !important;');
		expect(result.css).toContain('bottom: var(--pdf-sidebar-bottom, var(--reader-bottom-bar-height, 0px)) !important;');
	});
});

describe('embedPdfSelectors', () => {
	it('treats data-sidebar-id containers as sidebar chrome', () => {
		expect(embedPdfSelectors.chromeOrSidebar).toContain('[data-sidebar-id]');
	});
});
