import { describe, expect, it } from 'vitest';
import { comicTapAction, comicTapZones, comicPanTarget } from './comic-navigation';

describe('comic touch navigation', () => {
	it('mirrors physical edge actions for manga without mirroring menu access', () => {
		expect(comicTapAction('default', false, 0.05, 0.5)).toBe('backward');
		expect(comicTapAction('default', true, 0.05, 0.5)).toBe('forward');
		expect(comicTapAction('default', true, 0.5, 0.5)).toBe('menu');
		expect(comicTapAction('edge', false, 0.2, 0.5)).toBe('menu');
	});
	it('keeps the whole top area as menu in the one-handed layout', () => {
		expect(comicTapAction('one-handed', false, 0.8, 0.1)).toBe('menu');
		expect(comicTapAction('one-handed', false, 0.8, 0.7)).toBe('forward');
		expect(comicTapAction('one-handed', true, 0.2, 0.7)).toBe('forward');
		expect(comicTapAction('one-handed', true, 0.8, 0.7)).toBe('backward');
	});
	it('uses the same region data for preview and hit testing', () => {
		for (const layout of ['default', 'edge', 'one-handed', 'disabled'] as const) {
			for (const rtl of [true, false]) {
				for (const zone of comicTapZones(layout, rtl).slice(1)) {
					expect(comicTapAction(layout, rtl, zone.left + zone.width / 2, zone.top + zone.height / 2)).toBe(zone.action);
				}
			}
		}
		expect(comicTapAction('disabled', false, 0.05, 0.5)).toBe('menu');
	});
	it('pans with overlap and only permits turning after reaching a boundary', () => {
		expect(comicPanTarget(0, 1000, 400, 1)).toBe(340);
		expect(comicPanTarget(340, 1000, 400, 1)).toBe(600);
		expect(comicPanTarget(600, 1000, 400, 1)).toBeNull();
		expect(comicPanTarget(600, 1000, 400, -1)).toBe(260);
		expect(comicPanTarget(0, 200, 400, 1)).toBeNull();
	});
});
