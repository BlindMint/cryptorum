import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	fetchCachedFilterOptions,
	getCachedFilterOptions,
	invalidateFilterOptionsCache,
	resetFilterOptionsCacheForTest
} from './filterOptionsCache';

describe('filterOptionsCache', () => {
	const originalFetch = globalThis.fetch;

	beforeEach(() => {
		resetFilterOptionsCacheForTest();
	});

	afterEach(() => {
		globalThis.fetch = originalFetch;
		vi.restoreAllMocks();
	});

	it('caches filter options across calls and revalidates with If-None-Match on 304', async () => {
		const payload = {
			authors: [{ name: 'Dan Abnett', book_count: 5 }],
			series: [],
			genres: [],
			tags: [],
			formats: [{ name: 'epub', book_count: 5 }],
			publishers: [],
			languages: []
		};

		const fetchMock = vi.fn()
			.mockResolvedValueOnce(
				new Response(JSON.stringify(payload), {
					status: 200,
					headers: { ETag: '"fo-1-abc"' }
				})
			)
			.mockResolvedValueOnce(
				new Response(null, {
					status: 304,
					headers: { ETag: '"fo-1-abc"' }
				})
			);
		globalThis.fetch = fetchMock as typeof fetch;

		const url = '/api/filter-options?library_id=1';
		const first = await fetchCachedFilterOptions(url);
		expect(first?.authors[0].name).toBe('Dan Abnett');
		expect(getCachedFilterOptions(url)?.authors[0].name).toBe('Dan Abnett');
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// Within freshness window, returns cached value with zero network call.
		const second = await fetchCachedFilterOptions(url);
		expect(second?.authors[0].name).toBe('Dan Abnett');
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// After invalidation, revalidates with If-None-Match and reuses payload on 304.
		invalidateFilterOptionsCache();
		const third = await fetchCachedFilterOptions(url);
		expect(third?.authors[0].name).toBe('Dan Abnett');
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect((fetchMock.mock.calls[1][1] as RequestInit).headers).toEqual({ 'If-None-Match': '"fo-1-abc"' });
	});

	it('replaces cached data when server returns 200 with a new ETag after invalidation', async () => {
		const fetchMock = vi.fn()
			.mockResolvedValueOnce(
				new Response(JSON.stringify({ authors: [{ name: 'Old', book_count: 1 }] }), {
					status: 200,
					headers: { ETag: '"fo-1-old"' }
				})
			)
			.mockResolvedValueOnce(
				new Response(JSON.stringify({ authors: [{ name: 'Updated', book_count: 2 }] }), {
					status: 200,
					headers: { ETag: '"fo-2-new"' }
				})
			);
		globalThis.fetch = fetchMock as typeof fetch;

		const url = '/api/filter-options';
		await fetchCachedFilterOptions(url);
		invalidateFilterOptionsCache();
		const updated = await fetchCachedFilterOptions(url);
		expect(updated?.authors[0].name).toBe('Updated');
		expect(getCachedFilterOptions(url)?.authors[0].name).toBe('Updated');
	});

	it('deduplicates concurrent in-flight requests for the same URL', async () => {
		let resolveFetch!: (res: Response) => void;
		const fetchMock = vi.fn().mockImplementation(
			() =>
				new Promise<Response>((resolve) => {
					resolveFetch = resolve;
				})
		);
		globalThis.fetch = fetchMock as typeof fetch;

		const url = '/api/filter-options?library_id=2';
		const p1 = fetchCachedFilterOptions(url);
		const p2 = fetchCachedFilterOptions(url);
		expect(fetchMock).toHaveBeenCalledTimes(1);

		resolveFetch(new Response(JSON.stringify({ formats: [{ name: 'pdf', book_count: 3 }] }), { status: 200 }));
		const [r1, r2] = await Promise.all([p1, p2]);
		expect(r1?.formats[0].name).toBe('pdf');
		expect(r2?.formats[0].name).toBe('pdf');
	});
});
