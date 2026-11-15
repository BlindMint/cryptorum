import { describe, expect, it } from 'vitest';
import { newBulkDrafts, buildBulkOperations, bulkDraftError, moveBulkBook } from './bulk-metadata';

describe('bulk metadata requests', () => {
	it('starts with no pending changes', () => { expect(buildBulkOperations(newBulkDrafts())).toEqual({}); });
	it('keeps author names intact and preserves their order', () => {
		const drafts = newBulkDrafts(); drafts.authors = { mode: 'add', text: '', values: ['Doe, Jane', ' Second Author ', ''], rating: 0 };
		expect(buildBulkOperations(drafts)).toEqual({ authors: { mode: 'add', values: ['Doe, Jane', 'Second Author'] } });
	});
	it('does not send retained input values when clearing or sequencing', () => {
		const drafts = newBulkDrafts(); drafts.publisher.text = 'Old draft'; drafts.publisher.mode = 'clear'; drafts.series_number.text = 'VII'; drafts.series_number.mode = 'sequence';
		expect(buildBulkOperations(drafts)).toEqual({ publisher: { mode: 'clear' }, series_number: { mode: 'sequence' } });
	});
	it('ignores empty drafts and validates explicit sequences', () => {
		const drafts = newBulkDrafts(); drafts.authors.mode = 'replace'; expect(bulkDraftError(drafts, 1, 1)).toBe('');
		drafts.authors.mode = 'clear'; expect(bulkDraftError(drafts, 1, 1)).toBe('');
		drafts.series_number.mode = 'sequence'; expect(bulkDraftError(drafts, 1, 0)).not.toBe('');
	});
	it('encodes stars on the existing ten-point scale', () => {
		const drafts = newBulkDrafts(); drafts.rating.mode = 'set'; drafts.rating.rating = 4;
		expect(buildBulkOperations(drafts).rating).toEqual({ mode: 'set', value: 8 });
	});
	it('applies the default behavior as soon as a field has content', () => {
		const drafts = newBulkDrafts();
		drafts.authors.values = ['Doe, Jane']; drafts.publisher.text = ' Publisher '; drafts.series.text = 'Series';
		expect(buildBulkOperations(drafts)).toEqual({ authors: { mode: 'replace', values: ['Doe, Jane'] }, publisher: { mode: 'set', value: 'Publisher' }, series: { mode: 'set', value: 'Series' } });
		drafts.authors.values = ['']; drafts.publisher.text = ' '; drafts.series.text = '';
		expect(buildBulkOperations(drafts)).toEqual({});
	});
	it('uses explicit clear flags and restores retained drafts when unchecked', () => {
		const drafts = newBulkDrafts(); drafts.authors.values = ['Author']; drafts.authors.clear = true;
		expect(buildBulkOperations(drafts)).toEqual({ authors: { mode: 'clear' } });
		drafts.authors.clear = false;
		expect(buildBulkOperations(drafts)).toEqual({ authors: { mode: 'replace', values: ['Author'] } });
	});
	it('adds and removes tags together and supports clearing before adding', () => {
		const drafts = newBulkDrafts(); drafts.tags.text = ' New, Keep '; drafts.tags.removeText = 'Old';
		expect(buildBulkOperations(drafts).tags).toEqual({ mode: 'modify', values: ['New', 'Keep'], remove: ['Old'] });
		drafts.tags.clear = true;
		expect(buildBulkOperations(drafts).tags).toEqual({ mode: 'replace', values: ['New', 'Keep'] });
		drafts.tags.text = '';
		expect(buildBulkOperations(drafts).tags).toEqual({ mode: 'clear' });
		drafts.tags.clear = false;
		expect(buildBulkOperations(drafts).tags).toEqual({ mode: 'remove', values: ['Old'] });
		drafts.tags.removeText = '';
		expect(buildBulkOperations(drafts)).toEqual({});
	});
	it('does not send a sequence while the number field is marked clear', () => {
		const drafts = newBulkDrafts(); drafts.series_number.mode = 'sequence'; drafts.series_number.clear = true;
		expect(buildBulkOperations(drafts).series_number).toEqual({ mode: 'clear' });
	});
	it('reorders books without dropping or duplicating selection members', () => {
		expect(moveBulkBook([1, 2, 3], 3, 1)).toEqual([3, 1, 2]);
		expect(moveBulkBook([1, 2, 3], 1, 3)).toEqual([2, 3, 1]);
		expect(moveBulkBook([1, 2, 3], 99, 1)).toEqual([1, 2, 3]);
	});
});
