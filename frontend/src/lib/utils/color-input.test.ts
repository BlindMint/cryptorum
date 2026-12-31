import { describe, expect, it } from 'vitest';
import {
	isValidThemeColor,
	normalizeHexColor,
	parseColorInput,
	resolvePreviewColor,
	rgbComponentsToString,
	rgbStringToHex
} from './color-input';

describe('color-input utilities', () => {
	it('normalizes 3-digit and 6-digit hex colors', () => {
		expect(normalizeHexColor('#ABC')).toBe('#aabbcc');
		expect(normalizeHexColor('fff')).toBe('#ffffff');
		expect(normalizeHexColor(' #112233 ')).toBe('#112233');
		expect(normalizeHexColor('#12345')).toBeNull();
	});

	it('parses rgb() and bare comma/space triples', () => {
		expect(rgbStringToHex('rgb(255, 17, 0)')).toBe('#ff1100');
		expect(rgbStringToHex('17, 17, 17')).toBe('#111111');
		expect(rgbStringToHex('rgb(300, 0, 0)')).toBeNull();
		expect(rgbComponentsToString('#ff1100')).toBe('rgb(255, 17, 0)');
	});

	it('resolves valid and invalid preview colors safely', () => {
		expect(parseColorInput('#f0a')).toBe('#ff00aa');
		expect(parseColorInput('rgb(10, 20, 30)')).toBe('#0a141e');
		expect(isValidThemeColor('not-a-color')).toBe(false);
		expect(resolvePreviewColor('not-a-color', '#111111')).toBe('#111111');
	});
});
