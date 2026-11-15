import { describe, expect, it, vi } from 'vitest';
import { coverBadgeTextColor } from './cover-badges';
import { formatColors, getFormatColor } from '$lib/stores';

vi.mock('$app/environment', () => ({ browser: false }));

describe('cover badge contrast', () => {
	it('uses dark labels on bright fills and white labels on dark fills', () => {
		expect(coverBadgeTextColor('#ffffff')).toBe('#000000');
		expect(coverBadgeTextColor('#f59e0b')).toBe('#000000');
		expect(coverBadgeTextColor('#06b6d4')).toBe('#000000');
		expect(coverBadgeTextColor('#000000')).toBe('#ffffff');
		expect(coverBadgeTextColor('#5b21b6')).toBe('#ffffff');
	});

	it('keeps every configured format label above 4.5:1 contrast', () => {
		for (const [format, color] of Object.entries(formatColors)) {
			const badge = getFormatColor(format);
			const rgb = color.bg.match(/[\da-f]{2}/gi)!.map(hex => parseInt(hex, 16) / 255);
			const linear = rgb.map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
			const luminance = linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722;
			const contrast = badge.text === '#ffffff' ? 1.05 / (luminance + 0.05) : (luminance + 0.05) / 0.05;
			expect(badge.bg).toBe(color.bg);
			expect(contrast, `${format} label contrast`).toBeGreaterThanOrEqual(4.5);
		}
	});

	it('preserves case-insensitive lookup and unknown-format fallback', () => {
		expect(getFormatColor('EPUB')).toEqual(getFormatColor('epub'));
		expect(getFormatColor('unknown')).toEqual(getFormatColor('default'));
	});
});
