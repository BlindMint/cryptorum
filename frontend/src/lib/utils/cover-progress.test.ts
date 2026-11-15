import { describe, expect, it } from 'vitest';
import { bookHasCoverProgress, bookHasCoverProgressChip, formatCoverProgressPercent, getProgressChipAriaLabel } from './cover-progress';

describe('cover progress chips', () => {
	it.each([0, 0.1, 1, 33.333])('lets started books resume at %s percent without inventing progress', percent => {
		const book = { opened: true, status: 'reading', percent };
		expect(bookHasCoverProgressChip(book)).toBe(true);
		expect(formatCoverProgressPercent(percent)).toBe(Math.round(percent));
		expect(getProgressChipAriaLabel('Comic', percent, 'cbz')).toBe(`Continue reading Comic, ${Math.round(percent)}%`);
	});
	it('does not show a zero progress chip for unopened or reset books', () => {
		expect(bookHasCoverProgressChip({ opened: false, status: 'unread', percent: 0 })).toBe(false);
		expect(bookHasCoverProgressChip({ opened: false, status: 'reading', percent: 0 })).toBe(false);
		expect(bookHasCoverProgressChip({ opened: true, status: 'unread', percent: 0 })).toBe(false);
		expect(bookHasCoverProgressChip({ opened: true, status: 'finished', percent: 0 })).toBe(false);
		expect(bookHasCoverProgressChip(null)).toBe(false);
	});
	it('preserves positive-progress chips and avoids adding an empty progress bar', () => {
		expect(bookHasCoverProgressChip({ opened: true, percent: 100 })).toBe(true);
		expect(bookHasCoverProgressChip({ opened: 1, status: 'reading', percent: 0 })).toBe(true);
		expect(bookHasCoverProgress({ opened: true, percent: 0 })).toBe(false);
		expect(bookHasCoverProgress({ opened: true, percent: 1 })).toBe(true);
	});
});
