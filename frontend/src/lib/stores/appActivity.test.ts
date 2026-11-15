import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import type { ActivityJob } from '$lib/stores';

vi.mock('$app/environment', () => ({ browser: true }));

const job = (id: number, status = 'queued'): ActivityJob => ({
	id, status, job_type: 'bulk_metadata_update', title: 'Update six books',
	total_items: 6, completed_items: status === 'completed' ? 6 : 0, failed_items: 0, created_at: 1
});
const notification = (id: number) => ({ id: -id, source: 'job', kind: 'bulk_metadata_update', title: 'Updated', created_at: 1, job: job(id, 'completed') });
const response = (data: unknown, ok = true) => ({ ok, json: async () => data });
function deferred<T>() {
	let resolve!: (value: T) => void;
	const promise = new Promise<T>(done => { resolve = done; });
	return { promise, resolve };
}

beforeEach(() => {
	vi.resetModules();
	vi.useFakeTimers();
	vi.stubGlobal('window', { setTimeout, clearTimeout });
	vi.stubGlobal('document', { visibilityState: 'visible', addEventListener: vi.fn() });
	vi.stubGlobal('localStorage', { setItem: vi.fn(), getItem: () => null });
});
afterEach(() => { vi.clearAllTimers(); vi.useRealTimers(); vi.unstubAllGlobals(); });

async function setup() {
	const fetcher = vi.fn().mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [] } : []));
	vi.stubGlobal('fetch', fetcher);
	const stores = await import('$lib/stores');
	return { ...stores, fetcher };
}
const pendingInput = { job_type: 'bulk_metadata_update', title: 'Update six books', total_items: 6 };

describe('active job reconciliation', () => {
	it('removes a confirmed job that finished before its first active poll', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		expect(get(appActivity).activeJobs).toHaveLength(1);
		await appActivity.refresh();
		expect(fetcher.mock.calls.every(([url]) => String(url).includes('summary=1'))).toBe(true);
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('lets completion notifications override an older active jobs response', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [notification(1)] } : [job(1, 'running')]));
		await appActivity.refresh();
		expect(get(appActivity).notifications).toHaveLength(1);
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('reconciles completed jobs even when completion notifications are hidden', async () => {
		const { appActivity, notificationEventPreferences, fetcher } = await setup();
		notificationEventPreferences.setKey('completedJobs', false);
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, 1);
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [notification(1)] } : [job(1)]));
		await appActivity.refresh();
		expect(get(appActivity).notifications).toEqual([]);
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('preserves jobs confirmed during an older poll, then promptly fetches a new snapshot', async () => {
		const { appActivity, fetcher } = await setup();
		const notifications = deferred<ReturnType<typeof response>>();
		const jobs = deferred<ReturnType<typeof response>>();
		fetcher.mockReturnValueOnce(notifications.promise).mockReturnValueOnce(jobs.promise);
		const refresh = appActivity.refresh();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		notifications.resolve(response({ items: [] })); jobs.resolve(response([]));
		await refresh;
		expect(get(appActivity).activeJobs.map(item => item.id)).toEqual([1]);
		await vi.advanceTimersByTimeAsync(250);
		expect(fetcher).toHaveBeenCalledTimes(4);
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('uses completion observed during a pre-confirmation poll immediately', async () => {
		const { appActivity, fetcher } = await setup();
		const notifications = deferred<ReturnType<typeof response>>();
		fetcher.mockReturnValueOnce(notifications.promise).mockResolvedValueOnce(response([job(1)]));
		const refresh = appActivity.refresh();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		notifications.resolve(response({ items: [notification(1)] }));
		await refresh;
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('keeps unconfirmed submissions and unrelated running jobs visible', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [] } : [job(2, 'running')]));
		await appActivity.refresh();
		expect(get(appActivity).activeJobs.map(item => item.id)).toEqual([-1, 2]);
		appActivity.confirmPendingJob(token, job(1));
		await appActivity.refresh();
		expect(get(appActivity).activeJobs.map(item => item.id)).toEqual([2]);
	});

	it('does not treat a failed jobs request as an empty successful snapshot', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [] } : {}, url.includes('/notifications')));
		await appActivity.refresh();
		expect(get(appActivity).activeJobs.map(item => item.id)).toEqual([1]);
	});

	it('uses terminal notifications even when the active jobs request fails', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1));
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [notification(1)] } : {}, url.includes('/notifications')));
		await appActivity.refresh();
		expect(get(appActivity).activeJobs).toEqual([]);
	});

	it('replaces a confirmed group with its remaining active jobs without duplicates', async () => {
		const { appActivity, fetcher } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, [1, 2]);
		fetcher.mockImplementation(async (url: string) => response(url.includes('/notifications') ? { items: [notification(1)] } : [job(2, 'running')]));
		await appActivity.refresh();
		expect(get(appActivity).activeJobs.map(item => item.id)).toEqual([2]);
	});

	it.each(['completed', 'failed', 'cancelled', 'interrupted'])('does not list a returned %s job as active', async status => {
		const { appActivity } = await setup();
		const token = appActivity.startPendingJob(pendingInput);
		appActivity.confirmPendingJob(token, job(1, status));
		expect(get(appActivity).activeJobs).toEqual([]);
	});
});
