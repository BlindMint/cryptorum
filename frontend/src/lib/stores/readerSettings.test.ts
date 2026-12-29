import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { resolveComicSettings } from '$lib/utils/comic-settings';
vi.mock('$app/environment', () => ({ browser: true }));
beforeEach(() => {
	vi.resetModules(); vi.useFakeTimers();
	const data = new Map<string, string>();
	vi.stubGlobal('localStorage', { getItem: (key: string) => data.get(key) ?? null, setItem: (key: string, value: string) => data.set(key, value) });
	vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true }));
});
afterEach(() => { vi.clearAllTimers(); vi.useRealTimers(); vi.unstubAllGlobals(); });
describe('comic series preferences', () => {
	it('saves only changed values and inherits future global changes', async () => {
		const { readerSettings: store } = await import('./readerSettings');
		store.updateComic({ readingDirection: 'rtl', grayscale: true }, 'A');
		store.updateCbx({ fitMode: 'fit-height' });
		const value = get(store);
		expect(value.cbx.readingDirection).toBe('ltr');
		expect(value.cbx.grayscale).toBe(false);
		expect(value.comicSeriesOverrides?.A).toEqual({ readingDirection: 'rtl', grayscale: true });
		expect(resolveComicSettings(value.cbx, value.comicSeriesOverrides?.A).fitMode).toBe('fit-height');
		expect(resolveComicSettings(value.cbx, value.comicSeriesOverrides?.B).readingDirection).toBe('ltr');
	});
	it('persists locally and to the backend across reloads', async () => {
		const { readerSettings: store } = await import('./readerSettings');
		store.updateComic({ fitMode: 'fit-height', pageSpread: 'odd' }, 'A');
		await store.flushPendingSave();
		expect(JSON.parse(localStorage.getItem('readerSettings')!).comicSeriesOverrides.A.fitMode).toBe('fit-height');
		expect(JSON.parse(vi.mocked(fetch).mock.calls.at(-1)![1]!.body as string).reader.comicSeriesOverrides.A.pageSpread).toBe('odd');
		vi.resetModules();
		const reloaded = await import('./readerSettings');
		expect(get(reloaded.readerSettings).comicSeriesOverrides?.A.fitMode).toBe('fit-height');
	});
	it('saves globals explicitly and clears current conflicts without changing other series', async () => {
		const { readerSettings: store } = await import('./readerSettings');
		store.updateComic({ fitMode: 'actual-size', readingDirection: 'rtl' }, 'A');
		store.updateComic({ fitMode: 'fit-height' }, 'B');
		store.updateComic({ fitMode: 'fit-width' }, 'A', true);
		expect(get(store).cbx.fitMode).toBe('fit-width');
		expect(get(store).comicSeriesOverrides?.A).toEqual({ readingDirection: 'rtl' });
		expect(get(store).comicSeriesOverrides?.B).toEqual({ fitMode: 'fit-height' });
	});
	it('does not save unassigned comics implicitly', async () => {
		const { readerSettings: store } = await import('./readerSettings');
		store.updateComic({ fitMode: 'actual-size' }, '');
		expect(get(store).cbx.fitMode).toBe('fit-page');
		store.updateComic({ fitMode: 'fit-width' }, '', true);
		expect(get(store).cbx.fitMode).toBe('fit-width');
	});
	it('resets a series independently and removes values changed back to defaults', async () => {
		const { readerSettings: store } = await import('./readerSettings');
		store.update(value => ({ ...value, showReaderClock: true }));
		store.updateComic({ readingDirection: 'rtl', fitMode: 'fit-width' }, 'A');
		store.updateComic({ fitMode: 'fit-height' }, 'B');
		store.updateComic({ fitMode: 'fit-page' }, 'A');
		expect(get(store).comicSeriesOverrides?.A).toEqual({ readingDirection: 'rtl' });
		store.resetComicSeries('A');
		expect(get(store).comicSeriesOverrides?.A).toBeUndefined();
		expect(get(store).comicSeriesOverrides?.B.fitMode).toBe('fit-height');
		expect(get(store).showReaderClock).toBe(true);
		store.resetToDefaults();
		expect(get(store).showReaderClock).toBe(false);
	});
	it('migrates agreeing legacy comics, discards conflicts, and preserves series preferences', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ comicPreferencesVersion: 1,
			comicOverrides: { '1': { readingDirection: 'rtl' }, '2': { readingDirection: 'rtl' }, '3': { fitMode: 'fit-width' }, '4': { fitMode: 'actual-size' }, '5': { readingDirection: 'ltr' }, '6': { readingDirection: 'rtl' } },
			comicSeriesOverrides: { Existing: { readingDirection: 'rtl' } }
		}));
		vi.mocked(fetch).mockImplementation(async input => ({ ok: true, json: async () => ({ series: ({ '1': 'Agree', '2': 'Agree', '3': 'Conflict', '4': 'Conflict', '5': 'Existing', '6': '' } as Record<string, string>)[String(input).split('/').at(-1)!] }) }) as Response);
		const { readerSettings: store } = await import('./readerSettings');
		expect(resolveComicSettings(get(store).cbx).readingDirection).toBe('ltr');
		await store.migrateComicOverrides();
		expect(get(store).comicOverrides).toBeUndefined();
		expect(get(store).comicSeriesOverrides?.Agree).toEqual({ readingDirection: 'rtl' });
		expect(get(store).comicSeriesOverrides?.Conflict).toBeUndefined();
		expect(get(store).comicSeriesOverrides?.Existing).toEqual({ readingDirection: 'rtl' });
	});
	it('retains legacy preferences for retry when metadata cannot be fetched', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ comicPreferencesVersion: 1, comicOverrides: { '1': { readingDirection: 'rtl' } } }));
		vi.mocked(fetch).mockResolvedValueOnce({ ok: false, status: 503 } as Response);
		const error = vi.spyOn(console, 'error').mockImplementation(() => {});
		const { readerSettings: store } = await import('./readerSettings');
		await store.migrateComicOverrides();
		expect(get(store).comicOverrides?.['1']).toEqual({ readingDirection: 'rtl' });
		vi.mocked(fetch).mockResolvedValueOnce({ ok: true, json: async () => ({ series: 'Recovered' }) } as Response);
		await store.migrateComicOverrides();
		expect(get(store).comicSeriesOverrides?.Recovered).toEqual({ readingDirection: 'rtl' });
		error.mockRestore();
	});
	it('does not resurrect a series reset while legacy metadata is loading', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ comicPreferencesVersion: 1, comicOverrides: { '1': { readingDirection: 'rtl' } } }));
		let finish!: (value: Response) => void;
		vi.mocked(fetch).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
		const { readerSettings: store } = await import('./readerSettings');
		const migration = store.migrateComicOverrides();
		store.resetComicSeries('A');
		finish({ ok: true, json: async () => ({ series: 'A' }) } as Response);
		await migration;
		expect(get(store).comicSeriesOverrides?.A).toBeUndefined();
		expect(get(store).comicOverrides).toBeUndefined();
	});
	it('converts legacy series snapshots to sparse preferences without freezing untouched defaults', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ comicPreferencesVersion: 1, comicSeriesOverrides: { A: { fitMode: 'fit-page', scrollMode: 'paginated', readingDirection: 'rtl' } } }));
		const { readerSettings: store } = await import('./readerSettings');
		expect(get(store).comicSeriesOverrides?.A).toEqual({ readingDirection: 'rtl' });
		store.updateCbx({ fitMode: 'fit-width' });
		vi.resetModules();
		const reloaded = await import('./readerSettings');
		const value = get(reloaded.readerSettings);
		expect(resolveComicSettings(value.cbx, value.comicSeriesOverrides?.A).fitMode).toBe('fit-width');
		expect(resolveComicSettings(value.cbx, value.comicSeriesOverrides?.A).readingDirection).toBe('rtl');
	});
	it('migrates manga mode and opening size once without undoing later selections', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ cbx: { mangaMode: true, openingFitMode: 'fit-width', fitMode: 'fit-page' } }));
		const { readerSettings: store } = await import('./readerSettings');
		expect(get(store).cbx.readingDirection).toBe('rtl');
		expect(get(store).cbx.fitMode).toBe('fit-width');
		store.updateCbx({ readingDirection: 'ltr', fitMode: 'fit-height' });
		vi.resetModules();
		const reloaded = await import('./readerSettings');
		expect(get(reloaded.readerSettings).cbx.readingDirection).toBe('ltr');
		expect(get(reloaded.readerSettings).cbx.fitMode).toBe('fit-height');
	});

	it('splits comic display and controls settings from series-scoped reading settings', async () => {
		const { splitComicPatch } = await import('$lib/utils/comic-settings');
		const result = splitComicPatch({
			fitMode: 'fit-width',
			stripMaxWidthPercent: 120,
			vibrance: 130,
			saturation: 90,
			tapLayout: 'edge',
			autoHideControls: false
		});
		expect(result.scopedPatch).toEqual({ fitMode: 'fit-width', stripMaxWidthPercent: 120 });
		expect(result.globalPatch).toEqual({
			vibrance: 130,
			saturation: 90,
			tapLayout: 'edge',
			autoHideControls: false
		});
	});

	it('migrates legacy trueDark PDF view mode to inverted and preserves sepia', async () => {
		localStorage.setItem('readerSettings', JSON.stringify({ pdf: { viewMode: 'trueDark' } }));
		const { readerSettings: store } = await import('./readerSettings');
		expect(get(store).pdf.viewMode).toBe('inverted');
		store.updatePdf({ viewMode: 'sepia' });
		expect(get(store).pdf.viewMode).toBe('sepia');
	});
});
