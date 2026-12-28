import 'fake-indexeddb/auto';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
	ReadingProgressController,
	readingPositionAsLegacy,
	selectReaderFile,
	shouldApplyLocalCheckpoint,
	type ReadingPosition
} from './reading-progress';

function position(overrides: Partial<ReadingPosition> = {}): ReadingPosition {
	return {
		book_id: 1,
		file_id: 10,
		channel: 'standard',
		percent: 0,
		active_reader_mode: 'pdf',
		locators: {},
		source_hash: 'hash-one',
		revision: 0,
		updated_at_ms: 0,
		...overrides
	};
}

function jsonResponse(body: unknown, status = 200) {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

describe('ReadingProgressController', () => {
	it('persists a failed checkpoint and sends it after the reader is reopened', async () => {
		vi.spyOn(console, 'error').mockImplementation(() => undefined);
		let sessionStarts = 0;
		let checkpointAttempts = 0;
		const sentBodies: any[] = [];
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				sessionStarts += 1;
				return jsonResponse({
					session: { id: sessionStarts },
					position: position()
				}, 201);
			}
			if (url.endsWith('/position')) {
				checkpointAttempts += 1;
				const body = JSON.parse(String(init?.body));
				sentBodies.push(body);
				if (checkpointAttempts === 1) throw new Error('offline');
				return jsonResponse({
					status: 'ok',
					position: position({
						percent: body.percent,
						revision: 1,
						locators: {
							pdf: { revision: 1, locator: body.locator }
						}
					})
				});
			}
			return jsonResponse({ status: 'ok' });
		}));

		const first = new ReadingProgressController({
			bookId: 1001,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		await first.start();
		await first.checkpoint({
			readerMode: 'pdf',
			percent: 31,
			locator: { type: 'pdf_page', page: 228, total_pages: 736 }
		});
		expect(['offline', 'error']).toContain(first.state);

		const reopened = new ReadingProgressController({
			bookId: 1001,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		const restored = await reopened.start();
		expect(restored.percent).toBe(31);
		expect(sentBodies.at(-1)).toMatchObject({
			base_revision: 0,
			percent: 31,
			locator: { type: 'pdf_page', page: 228 }
		});
		expect(reopened.state).toBe('synced');
		first.destroy();
		reopened.destroy();
	});

	it('retries an unacknowledged checkpoint with the same ordering values', async () => {
		vi.spyOn(console, 'error').mockImplementation(() => undefined);
		const bodies: any[] = [];
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 12 }, position: position() }, 201);
			}
			if (url.endsWith('/position')) {
				const body = JSON.parse(String(init?.body));
				bodies.push(body);
				if (bodies.length === 1) throw new Error('response lost');
				return jsonResponse({
					status: 'ok',
					position: position({
						percent: body.percent,
						revision: body.client_sequence,
						locators: {
							pdf: { revision: body.client_sequence, locator: body.locator }
						}
					})
				});
			}
			return jsonResponse({ status: 'ok' });
		}));

		const controller = new ReadingProgressController({
			bookId: 1003,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		await controller.start();
		await controller.checkpoint({
			readerMode: 'pdf',
			percent: 10,
			locator: { type: 'pdf_page', page: 2, total_pages: 10 }
		});
		await controller.checkpoint({
			readerMode: 'pdf',
			percent: 20,
			locator: { type: 'pdf_page', page: 3, total_pages: 10 }
		});

		expect(bodies.map((body) => [body.client_sequence, body.base_revision, body.percent])).toEqual([
			[1, 0, 10],
			[1, 0, 10],
			[2, 1, 20]
		]);
		expect(controller.state).toBe('synced');
		controller.destroy();
	});

	it('does not flush a near-zero local outbox over substantial remote progress', async () => {
		const bodies: any[] = [];
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({
					session: { id: 44 },
					position: position({
						percent: 44.3537,
						revision: 272,
						updated_at_ms: 1_000,
						locators: {
							pdf: { revision: 272, locator: { type: 'pdf_page', page: 327, total_pages: 736 } }
						}
					})
				}, 201);
			}
			if (url.endsWith('/position')) {
				bodies.push(JSON.parse(String(init?.body)));
				return jsonResponse({ status: 'ok', position: position({ percent: 0, revision: 273 }) });
			}
			return jsonResponse({ status: 'ok' });
		}));

		const failedRestore = new ReadingProgressController({
			bookId: 1226,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		await failedRestore.start();
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
			if (String(input).endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 45 }, position: position({ percent: 0 }) }, 201);
			}
			throw new Error('offline');
		}));
		vi.spyOn(console, 'error').mockImplementation(() => undefined);
		await failedRestore.checkpoint({
			readerMode: 'pdf',
			percent: 0,
			locator: { type: 'pdf_page', page: 1, total_pages: 1 }
		});

		const reopened = new ReadingProgressController({
			bookId: 1226,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({
					session: { id: 46 },
					position: position({
						percent: 44.3537,
						revision: 272,
						updated_at_ms: 1_000,
						locators: {
							pdf: { revision: 272, locator: { type: 'pdf_page', page: 327, total_pages: 736 } }
						}
					})
				}, 201);
			}
			if (url.endsWith('/position')) {
				bodies.push(JSON.parse(String(init?.body)));
				return jsonResponse({ status: 'ok', position: position({ percent: 0, revision: 273 }) });
			}
			return jsonResponse({ status: 'ok' });
		}));
		const restored = await reopened.start();
		expect(restored.percent).toBe(44.3537);
		expect(bodies).toEqual([]);
		expect(reopened.state).toBe('synced');
		failedRestore.destroy();
		reopened.destroy();
	});

	it('still flushes a newer local checkpoint that moved forward', async () => {
		expect(shouldApplyLocalCheckpoint(
			position({ percent: 42, updated_at_ms: 100 }),
			{ checkpoint: { readerMode: 'pdf', percent: 50 }, updatedAt: 200 }
		)).toBe(true);
		expect(shouldApplyLocalCheckpoint(
			position({ percent: 42, updated_at_ms: 300 }),
			{ checkpoint: { readerMode: 'pdf', percent: 50 }, updatedAt: 200 }
		)).toBe(false);
		expect(shouldApplyLocalCheckpoint(
			position({ percent: 44.3537, updated_at_ms: 100 }),
			{ checkpoint: { readerMode: 'pdf', percent: 0 }, updatedAt: 999 }
		)).toBe(false);
	});

	it('ignores a mode locator captured at an older shared revision', () => {
		const legacy = readingPositionAsLegacy(position({
			percent: 42,
			revision: 5,
			locators: {
				epub_paginated: {
					revision: 4,
					locator: { type: 'epub_cfi', cfi: 'epubcfi(/6/2)' }
				}
			}
		}), 'epub_paginated');

		expect(legacy?.percent).toBe(42);
		expect(legacy?.cfi).toBeUndefined();
	});

	it('normalizes the first and last speed-reader words to 0 and 100 percent', async () => {
		const bodies: any[] = [];
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 9 }, position: position({ channel: 'speed', active_reader_mode: 'speed' }) }, 201);
			}
			if (url.endsWith('/position')) {
				const body = JSON.parse(String(init?.body));
				bodies.push(body);
				return jsonResponse({ status: 'ok', position: position({ channel: 'speed', active_reader_mode: 'speed', percent: body.percent, revision: bodies.length }) });
			}
			return jsonResponse({ status: 'ok' });
		}));
		const controller = new ReadingProgressController({
			bookId: 1002,
			file: { id: 10, format: 'epub', hash: 'hash-one' },
			channel: 'speed',
			readerMode: 'speed'
		});
		await controller.start();
		await controller.checkpoint({ readerMode: 'speed', percent: 0, locator: { type: 'word_index', word_index: 0, word_count: 11 } });
		await controller.checkpoint({ readerMode: 'speed', percent: 100, locator: { type: 'word_index', word_index: 10, word_count: 11 }, reachedEnd: true });
		expect(bodies.map((body) => body.percent)).toEqual([0, 100]);
		controller.destroy();
	});

	it('reports cumulative active time without counting inactive intervals', async () => {
		let now = 100_000;
		vi.spyOn(Date, 'now').mockImplementation(() => now);
		let active = true;
		const activityBodies: any[] = [];
		let endBody: any = null;
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 22 }, position: position() }, 201);
			}
			if (url.endsWith('/activity')) {
				activityBodies.push(JSON.parse(String(init?.body)));
				return jsonResponse({ status: 'ok' });
			}
			if (url.endsWith('/reading-sessions/22')) {
				endBody = JSON.parse(String(init?.body));
				return jsonResponse({ status: 'ok' });
			}
			return jsonResponse({ status: 'ok' });
		}));

		const controller = new ReadingProgressController({
			bookId: 1004,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf',
			isActivityActive: () => active,
			idleTimeoutMs: null
		});
		await controller.start();

		now = 115_000;
		(controller as any).accrueActivity.call(controller);
		await (controller as any).sendActivityHeartbeat.call(controller);
		active = false;
		now = 130_000;
		(controller as any).accrueActivity.call(controller);
		active = true;
		now = 145_000;
		(controller as any).accrueActivity.call(controller);
		await (controller as any).sendActivityHeartbeat.call(controller);
		await controller.end();

		expect(activityBodies).toEqual([
			{ active_seconds: 15 },
			{ active_seconds: 30 }
		]);
		expect(endBody).toEqual({ active_seconds: 30 });
		controller.destroy();
	});

	it('accrues background audio activity when allowBackgroundPlayback is enabled', async () => {
		let now = 200_000;
		vi.spyOn(Date, 'now').mockImplementation(() => now);
		let endBody: any = null;
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 33 }, position: position({ active_reader_mode: 'audio' }) }, 201);
			}
			if (url.endsWith('/reading-sessions/33')) {
				endBody = JSON.parse(String(init?.body));
				return jsonResponse({ status: 'ok' });
			}
			return jsonResponse({ status: 'ok' });
		}));

		const controller = new ReadingProgressController({
			bookId: 1005,
			file: { id: 10, format: 'mp3', hash: 'hash-audio' },
			channel: 'standard',
			readerMode: 'audio',
			isActivityActive: () => true,
			idleTimeoutMs: null,
			allowBackgroundPlayback: true
		});
		await controller.start();

		// Simulate blurred/backgrounded window
		(controller as any).windowFocused = false;
		now = 220_000;
		(controller as any).accrueActivity.call(controller);
		await controller.end();

		expect(endBody).toEqual({ active_seconds: 20 });
		controller.destroy();
	});

	it('dispatches keepalive position before ending session on keepalive unload', async () => {
		const calls: Array<{ url: string; keepalive?: boolean; method?: string }> = [];
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			calls.push({ url, keepalive: init?.keepalive, method: init?.method });
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 55 }, position: position() }, 201);
			}
			return jsonResponse({ status: 'ok', position: position({ revision: 1 }) });
		}));

		const controller = new ReadingProgressController({
			bookId: 1006,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		await controller.start();
		// Queue a pending checkpoint without awaiting flush (simulating unload)
		(controller as any).pending = {
			readerMode: 'pdf',
			percent: 55,
			locator: { type: 'pdf_page', page: 5, total_pages: 10 }
		};
		await controller.end(true);

		expect(calls.slice(1)).toEqual([
			{ url: '/api/books/1006/reading-sessions/55/position', keepalive: true, method: 'PUT' },
			{ url: '/api/books/1006/reading-sessions/55', keepalive: true, method: 'PUT' }
		]);
		controller.destroy();
	});

	it('skips verifyAuthority while a checkpoint is in flight to avoid false conflicts', async () => {
		let positionGetCalls = 0;
		let resolvePut!: () => void;
		const putGate = new Promise<void>((resolve) => { resolvePut = resolve; });
		vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
			const url = String(input);
			if (url.endsWith('/reading-sessions')) {
				return jsonResponse({ session: { id: 77 }, position: position({ revision: 1 }) }, 201);
			}
			if (url.endsWith('/position') && init?.method === 'PUT') {
				await putGate;
				return jsonResponse({ status: 'ok', position: position({ percent: 25, revision: 2 }) });
			}
			if (url.endsWith('/position')) {
				positionGetCalls += 1;
				return jsonResponse({ status: 'ok', position: position({ percent: 25, revision: 2 }) });
			}
			return jsonResponse({ status: 'ok' });
		}));

		const controller = new ReadingProgressController({
			bookId: 1007,
			file: { id: 10, format: 'pdf', hash: 'hash-one' },
			channel: 'standard',
			readerMode: 'pdf'
		});
		await controller.start();
		const cpPromise = controller.checkpoint({
			readerMode: 'pdf',
			percent: 25,
			locator: { type: 'pdf_page', page: 3, total_pages: 12 }
		});
		await controller.verifyAuthority();
		expect(positionGetCalls).toBe(0);
		expect(controller.state).not.toBe('conflict');
		resolvePut();
		await cpPromise;
		expect(controller.state).toBe('synced');
		controller.destroy();
	});

	it('selectReaderFile prefers explicit file_id over format order', () => {
		const files = [
			{ id: 10, format: 'epub', path: '/books/first.epub' },
			{ id: 11, format: 'epub', path: '/books/second.epub' },
			{ id: 12, format: 'pdf', path: '/books/scan.pdf' }
		];
		expect(selectReaderFile(files, 'epub', ['epub'], '11')?.id).toBe(11);
		expect(selectReaderFile(files, 'epub', ['epub'], 12)?.id).toBe(12);
		expect(selectReaderFile(files, 'pdf', ['epub'], null)?.id).toBe(12);
		expect(selectReaderFile(files, '', ['pdf'], undefined)?.id).toBe(12);
	});
});
