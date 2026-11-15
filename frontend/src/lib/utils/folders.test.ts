import { describe, expect, it } from 'vitest';
import { coveringLibraries, folderHref, parentFolder, selectedBookIds, type FolderEntry } from './folders';

describe('folder navigation and selection', () => {
	it('encodes folder links including punctuation and non-ASCII names', () => {
		const url = new URL(folderHref('root', '作者/A & B#1', 'grid'), 'https://example.test');
		expect(url.searchParams.get('path')).toBe('作者/A & B#1');
		expect(url.searchParams.get('view')).toBe('grid');
		expect(parentFolder('Author/Series')).toBe('Author');
		expect(parentFolder('Author')).toBe('');
	});
	it('deduplicates metadata editing across formats and ignores unindexed files', () => {
		const entries = [{ catalog: { book_id: 1 } }, { catalog: { book_id: 1 } }, { catalog: { book_id: 2 } }, {}] as FolderEntry[];
		expect(selectedBookIds(entries)).toEqual([1, 2]);
	});
	it('requires real directory boundaries and a library covering every selected file', () => {
		const libraries = [{ id: 1, name: 'All', paths: ['/books'] }, { id: 2, name: 'Nested', paths: ['/books/Author'] }];
		expect(coveringLibraries(libraries, ['/books/Author/a.epub']).map(library => library.id)).toEqual([2, 1]);
		expect(coveringLibraries(libraries, ['/books/Author/a.epub', '/books/Other/b.pdf']).map(library => library.id)).toEqual([1]);
		expect(coveringLibraries(libraries, ['/books-private/secret.epub'])).toEqual([]);
	});
});
