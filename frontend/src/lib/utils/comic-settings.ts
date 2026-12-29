import type { CbxReaderSetting } from '$lib/stores/readerSettings';

// These keys were stored in legacy per-comic and series snapshots.
export const comicReadingKeys = ['fitMode', 'scrollMode', 'readingDirection', 'pageSpread', 'stripMaxWidthPercent', 'stripGap', 'widePagesAlone', 'landscapeSpreads'] as const;
export const comicGlobalKeys = [
	'backgroundColor', 'vibrance', 'saturation', 'grayscale', 'invertColors',
	'tapLayout', 'doubleTapZoom', 'navigateToPan', 'animatePageTurns', 'showPageNumber',
	'stripStep', 'showNavigationArrowsDesktop', 'showNavigationArrowsMobile',
	'autoHideControls', 'useStandardFullscreen'
] as const;
const comicGlobalKeySet = new Set<string>(comicGlobalKeys);

export type ComicReadingSettings = Pick<CbxReaderSetting, typeof comicReadingKeys[number]>;
export type ComicSeriesSettings = Partial<CbxReaderSetting>;

export function isComicGlobalKey(key: string): boolean {
	return comicGlobalKeySet.has(key);
}

export function splitComicPatch(patch: Partial<CbxReaderSetting>): {
	globalPatch: Partial<CbxReaderSetting>;
	scopedPatch: Partial<CbxReaderSetting>;
} {
	const globalPatch: Partial<CbxReaderSetting> = {};
	const scopedPatch: Partial<CbxReaderSetting> = {};
	for (const [key, value] of Object.entries(patch)) {
		if (value === undefined) continue;
		if (comicGlobalKeySet.has(key)) {
			(globalPatch as Record<string, unknown>)[key] = value;
		} else {
			(scopedPatch as Record<string, unknown>)[key] = value;
		}
	}
	return { globalPatch, scopedPatch };
}

export function resolveComicSettings(defaults: CbxReaderSetting, series?: ComicSeriesSettings): CbxReaderSetting {
	return { ...defaults, ...series, mangaMode: false };
}

export function comicSettingsPatch(defaults: CbxReaderSetting, patch: ComicSeriesSettings): ComicSeriesSettings {
	return Object.fromEntries(Object.entries(patch).filter(([key, value]) =>
		key in defaults && value !== undefined && value !== defaults[key as keyof CbxReaderSetting]
	)) as ComicSeriesSettings;
}
