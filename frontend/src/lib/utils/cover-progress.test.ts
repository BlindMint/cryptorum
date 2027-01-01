import { describe, expect, it } from 'vitest';
import {
	bookHasCoverProgress,
	bookHasCoverProgressChip,
	formatCoverProgressPercent,
	formatProgressLabel,
	formatProgressPercent,
	getProgressChipAriaLabel
} from './cover-progress';

describe('cover progress chips', () => {
	it.each([
		[0, '0'],
		[0.04, '0'],
		[0.1, '0.1'],
		[1, '1.0'],
		[10, '10.0'],
		[33.333, '33.3'],
		[99.94, '99.9'],
		[99.96, '100'],
		[100, '100']
	])('formats progress %s as %s%%', (percent, expected) => {
		const book = { opened: true, status: 'reading', percent };
		expect(bookHasCoverProgressChip(book)).toBe(true);
		expect(formatProgressPercent(percent)).toBe(expected);
		expect(formatProgressLabel(percent)).toBe(`${expected}%`);
		expect(formatCoverProgressPercent(percent)).toBe(expected);
		expect(getProgressChipAriaLabel('Comic', percent, 'cbz')).toBe(`Continue reading Comic, ${expected}%`);
	});
	it('clamps out-of-range and invalid percentages', () => {
		expect(formatProgressPercent(-12)).toBe('0');
		expect(formatProgressPercent(145)).toBe('100');
		expect(formatProgressPercent(null)).toBe('0');
		expect(formatProgressPercent(undefined)).toBe('0');
		expect(formatProgressPercent(Number.NaN)).toBe('0');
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
