import type { CbxReaderSetting } from '$lib/stores/readerSettings';

// These keys were stored in legacy per-comic and series snapshots.
export const comicReadingKeys = ['fitMode', 'scrollMode', 'readingDirection', 'pageSpread', 'stripMaxWidthPercent', 'stripGap', 'widePagesAlone', 'landscapeSpreads'] as const;
export type ComicReadingSettings = Pick<CbxReaderSetting, typeof comicReadingKeys[number]>;
export type ComicSeriesSettings = Partial<CbxReaderSetting>;

export function resolveComicSettings(defaults: CbxReaderSetting, series?: ComicSeriesSettings): CbxReaderSetting {
	return { ...defaults, ...series, mangaMode: false };
}

export function comicSettingsPatch(defaults: CbxReaderSetting, patch: ComicSeriesSettings): ComicSeriesSettings {
	return Object.fromEntries(Object.entries(patch).filter(([key, value]) =>
		key in defaults && value !== undefined && value !== defaults[key as keyof CbxReaderSetting]
	)) as ComicSeriesSettings;
}
