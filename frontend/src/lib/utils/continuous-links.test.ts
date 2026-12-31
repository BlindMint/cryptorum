import { describe, expect, it } from 'vitest';
import { classifyContinuousLink, findContinuousAnchorTarget } from './continuous-links';

describe('continuous-links', () => {
	it('classifies internal fragment, legacy media, relative html, and external links', () => {
		expect(classifyContinuousLink('#filepos711423')).toEqual({
			kind: 'internal',
			href: '#filepos711423',
			fragment: 'filepos711423'
		});
		expect(
			classifyContinuousLink('/api/books/10936/continuous/media/The_Ultimate_split_037.html#filepos711423')
		).toEqual({
			kind: 'internal',
			href: '/api/books/10936/continuous/media/The_Ultimate_split_037.html#filepos711423',
			fragment: 'filepos711423'
		});
		expect(
			classifyContinuousLink('/api/books/10936/continuous/media/The_Ultimate_split_037.html#filepos711423?file_id=10921')
		).toEqual({
			kind: 'internal',
			href: '/api/books/10936/continuous/media/The_Ultimate_split_037.html#filepos711423?file_id=10921',
			fragment: 'filepos711423'
		});
		expect(classifyContinuousLink('chapter15.xhtml#sec%201')).toEqual({
			kind: 'internal',
			href: 'chapter15.xhtml#sec%201',
			fragment: 'sec 1'
		});
		expect(classifyContinuousLink('https://example.com')).toEqual({
			kind: 'external',
			href: 'https://example.com',
			fragment: ''
		});
		expect(classifyContinuousLink('mailto:test@example.com')).toEqual({
			kind: 'ignore',
			href: 'mailto:test@example.com',
			fragment: ''
		});
	});

	it('resolves in-book ToC anchor targets via ownerDocument.getElementById and fallback selectors', () => {
		const targetEl = {
			id: 'filepos711423',
			tagName: 'H1',
			textContent: 'The Aftermath',
			getAttribute: () => null
		} as unknown as HTMLElement;

		const container = {
			ownerDocument: {
				getElementById: (id: string) => (id === 'filepos711423' ? targetEl : null)
			},
			contains: (el: unknown) => el === targetEl,
			querySelector: () => null,
			querySelectorAll: () => [targetEl]
		} as unknown as HTMLElement;

		const found = findContinuousAnchorTarget(container, {
			id: 'filepos711423',
			href: '#filepos711423',
			label: 'Chapter 15 The Aftermath'
		});
		expect(found).toBe(targetEl);

		const foundByHeading = findContinuousAnchorTarget(container, {
			label: 'The   Aftermath'
		});
		expect(foundByHeading).toBe(targetEl);
	});
});
