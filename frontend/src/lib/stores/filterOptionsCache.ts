export interface FilterOptionItem {
	name: string;
	value?: string;
	book_count: number;
}

export interface FilterOptionsPayload {
	authors: FilterOptionItem[];
	series: FilterOptionItem[];
	genres: FilterOptionItem[];
	tags: FilterOptionItem[];
	formats: FilterOptionItem[];
	publishers: FilterOptionItem[];
	languages: FilterOptionItem[];
}

interface CacheEntry {
	data: FilterOptionsPayload;
	etag: string | null;
	fetchedAt: number;
}

const MAX_CACHE_ENTRIES = 32;
const DEFAULT_FRESH_MS = 15_000;

const cache = new Map<string, CacheEntry>();
const inFlight = new Map<string, Promise<FilterOptionsPayload | null>>();

function normalizeList(raw: unknown): FilterOptionItem[] {
	if (!Array.isArray(raw)) return [];
	return raw.map((item: any) => ({
		name: typeof item?.name === 'string' ? item.name : '',
		...(typeof item?.value === 'string' ? { value: item.value } : {}),
		book_count: Number(item?.book_count ?? 0)
	}));
}

function normalizePayload(raw: any): FilterOptionsPayload {
	return {
		authors: normalizeList(raw?.authors),
		series: normalizeList(raw?.series),
		genres: normalizeList(raw?.genres),
		tags: normalizeList(raw?.tags),
		formats: normalizeList(raw?.formats),
		publishers: normalizeList(raw?.publishers),
		languages: normalizeList(raw?.languages)
	};
}

function writeCache(url: string, entry: CacheEntry) {
	if (cache.has(url)) {
		cache.delete(url);
	} else if (cache.size >= MAX_CACHE_ENTRIES) {
		const oldestKey = cache.keys().next().value;
		if (oldestKey !== undefined) {
			cache.delete(oldestKey);
		}
	}
	cache.set(url, entry);
}

/** Synchronously read cached filter options (if any) so UI renders without flicker. */
export function getCachedFilterOptions(url: string): FilterOptionsPayload | null {
	return cache.get(url)?.data ?? null;
}

/** Mark all cached scopes stale so the next read revalidates via ETag / fresh fetch. */
export function invalidateFilterOptionsCache(clearAll = false): void {
	if (clearAll) {
		cache.clear();
		return;
	}
	for (const entry of cache.values()) {
		entry.fetchedAt = 0;
	}
}

export async function fetchCachedFilterOptions(
	url: string,
	options: { force?: boolean; signal?: AbortSignal; freshMs?: number } = {}
): Promise<FilterOptionsPayload | null> {
	const { force = false, signal, freshMs = DEFAULT_FRESH_MS } = options;
	const existing = cache.get(url);

	if (!force && existing && Date.now() - existing.fetchedAt < freshMs) {
		return existing.data;
	}

	// Reuse concurrent in-flight fetch for the same URL (e.g. hover prefetch + click)
	// unless caller explicitly passed a custom AbortSignal or forced refresh.
	if (!force && !signal) {
		const pending = inFlight.get(url);
		if (pending) return pending;
	}

	const headers: Record<string, string> = {};
	if (existing?.etag) {
		headers['If-None-Match'] = existing.etag;
	}

	const run = (async (): Promise<FilterOptionsPayload | null> => {
		const res = await fetch(url, {
			credentials: 'same-origin',
			cache: 'no-cache',
			headers,
			signal
		});

		if (res.status === 304 && existing) {
			const refreshed: CacheEntry = {
				data: existing.data,
				etag: res.headers.get('ETag') || existing.etag,
				fetchedAt: Date.now()
			};
			writeCache(url, refreshed);
			return refreshed.data;
		}

		if (!res.ok) {
			return existing?.data ?? null;
		}

		const data = normalizePayload(await res.json());
		writeCache(url, {
			data,
			etag: res.headers.get('ETag'),
			fetchedAt: Date.now()
		});
		return data;
	})();

	if (!signal) {
		inFlight.set(url, run);
		run.finally(() => {
			if (inFlight.get(url) === run) {
				inFlight.delete(url);
			}
		});
	}

	return run;
}

/** Fire-and-forget warm-up (e.g. on hover/focus of the Filters button). */
export function prefetchFilterOptions(url: string): void {
	void fetchCachedFilterOptions(url).catch(() => {
		// Prefetch failures are harmless; clicking Filters will retry.
	});
}

export function resetFilterOptionsCacheForTest(): void {
	cache.clear();
	inFlight.clear();
}
