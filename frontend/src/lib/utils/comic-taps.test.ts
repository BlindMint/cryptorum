import { describe, expect, it } from 'vitest';
import { isComicDoubleTap, isComicShortTap } from './comic-taps';

describe('comic physical taps', () => {
	const first = { x: 100, y: 100, time: 1000, pointerType: 'touch' };
	it('recognizes nearby consecutive taps from the same input', () => {
		expect(isComicDoubleTap(first, { ...first, x: 110, time: 1200 })).toBe(true);
	});
	it('rejects stale, duplicated, reordered, distant, and mixed-input events', () => {
		for (const next of [
			{ ...first, time: 60000 }, { ...first }, { ...first, time: 900 },
			{ ...first, time: 1200, x: 200 }, { ...first, time: 1200, pointerType: 'mouse' }
		]) expect(isComicDoubleTap(first, next)).toBe(false);
		expect(isComicDoubleTap(null, first)).toBe(false);
	});
	it('excludes long holds, drags, and interrupted event sequences', () => {
		expect(isComicShortTap(1000, 1100, false)).toBe(true);
		expect(isComicShortTap(1000, 1600, false)).toBe(false);
		expect(isComicShortTap(1000, 1100, true)).toBe(false);
		expect(isComicShortTap(1000, 900, false)).toBe(false);
	});
});
