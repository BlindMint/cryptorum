import type { CbxReaderSetting } from '$lib/stores/readerSettings';

export type ComicTapAction = 'menu' | 'forward' | 'backward';
export interface ComicTapZone { left: number; top: number; width: number; height: number; action: ComicTapAction }

export function comicTapZones(layout: CbxReaderSetting['tapLayout'], rtl: boolean): ComicTapZone[] {
	const menu: ComicTapZone = { left: 0, top: 0, width: 1, height: 1, action: 'menu' };
	if (layout === 'disabled') return [menu];
	if (layout === 'one-handed') return [menu,
		{ left: rtl ? 0.67 : 0, top: 0.33, width: 0.33, height: 0.67, action: 'backward' },
		{ left: rtl ? 0 : 0.33, top: 0.33, width: 0.67, height: 0.67, action: 'forward' }];
	const edge = layout === 'edge' ? 0.15 : 0.28;
	return [menu, { left: 0, top: 0, width: edge, height: 1, action: rtl ? 'forward' : 'backward' },
		{ left: 1 - edge, top: 0, width: edge, height: 1, action: rtl ? 'backward' : 'forward' }];
}

export function comicTapAction(layout: CbxReaderSetting['tapLayout'], rtl: boolean, x: number, y: number): ComicTapAction {
	return comicTapZones(layout, rtl).reverse().find(zone => x >= zone.left && x <= zone.left + zone.width && y >= zone.top && y <= zone.top + zone.height)?.action ?? 'menu';
}

export function comicPanTarget(position: number, extent: number, viewport: number, direction: -1 | 1): number | null {
	const target = Math.max(0, Math.min(Math.max(0, extent - viewport), position + direction * viewport * 0.85));
	return Math.abs(target - position) > 2 ? target : null;
}
