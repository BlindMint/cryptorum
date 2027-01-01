<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import BookCoverFrame from '$lib/components/BookCoverFrame.svelte';
	import { getCoverThumbUrl } from '$lib/utils/covers';
	import { formatProgressLabel } from '$lib/utils/cover-progress';

	const PAGE_SIZE = 30;

	let history = $state<any[]>([]);
	let total = $state(0);
	let hasMore = $state(false);
	let loading = $state(true);
	let loadingMore = $state(false);
	let error = $state('');

	let searchQuery = $state('');
	let readerType = $state('');
	let daysRange = $state('30');
	let searchDebounceTimer: number | null = null;
	let requestVersion = 0;

	let hasCustomFilters = $derived(Boolean(searchQuery.trim() || readerType || daysRange !== '30'));

	onMount(() => {
		void fetchHistory(false);
	});

	onDestroy(() => {
		if (searchDebounceTimer !== null) {
			window.clearTimeout(searchDebounceTimer);
		}
	});

	function buildHistoryUrl(offset: number): string {
		const params = new URLSearchParams();
		params.set('paginated', '1');
		params.set('limit', String(PAGE_SIZE));
		params.set('offset', String(offset));
		params.set('days', daysRange);
		if (searchQuery.trim()) params.set('q', searchQuery.trim());
		if (readerType) params.set('reader_type', readerType);
		return `/api/history?${params.toString()}`;
	}

	async function fetchHistory(append = false) {
		const version = ++requestVersion;
		if (append) {
			loadingMore = true;
		} else {
			loading = true;
			error = '';
		}

		try {
			const offset = append ? history.length : 0;
			const res = await fetch(buildHistoryUrl(offset), { cache: 'no-store' });
			if (res.status === 401) {
				window.location.href = '/login';
				return;
			}
			if (!res.ok) {
				throw new Error(`HTTP ${res.status}`);
			}
			const data = await res.json();
			if (version !== requestVersion) return;

			if (Array.isArray(data)) {
				history = append ? [...history, ...data] : data;
				total = history.length;
				hasMore = false;
			} else {
				const items = Array.isArray(data.items) ? data.items : [];
				history = append ? [...history, ...items] : items;
				total = typeof data.total === 'number' ? data.total : history.length;
				hasMore = Boolean(data.has_more);
			}
		} catch (e) {
			if (version !== requestVersion) return;
			console.error('Failed to fetch history:', e);
			if (!append) {
				history = [];
				total = 0;
				hasMore = false;
			}
			error = 'Failed to load reading history. Please try again.';
		} finally {
			if (version === requestVersion) {
				loading = false;
				loadingMore = false;
			}
		}
	}

	function handleSearchInput() {
		if (searchDebounceTimer !== null) {
			window.clearTimeout(searchDebounceTimer);
		}
		searchDebounceTimer = window.setTimeout(() => {
			searchDebounceTimer = null;
			void fetchHistory(false);
		}, 250);
	}

	function resetFilters() {
		searchQuery = '';
		readerType = '';
		daysRange = '30';
		void fetchHistory(false);
	}

	async function deleteHistoryItem(item: any) {
		if (!confirm('Delete this reading session?')) return;
		try {
			const res = await fetch(`/api/books/${item.book_id}/sessions/${item.session_id}`, {
				method: 'DELETE'
			});
			if (res.ok) {
				history = history.filter((entry) => entry.session_id !== item.session_id);
				total = Math.max(0, total - 1);
			}
		} catch (e) {
			console.error('Failed to delete history item:', e);
		}
	}

	function formatReaderLabel(value: string): string {
		switch ((value || '').toLowerCase()) {
			case 'epub':
			case 'normal':
				return 'eBook Reader';
			case 'pdf':
				return 'PDF Reader';
			case 'cbx':
			case 'comic':
				return 'Comic Reader';
			case 'speed':
				return 'Speed Reader';
			case 'audio':
				return 'Audio Player';
			default:
				return value || 'Reader';
		}
	}

	function formatDate(timestamp: number) {
		const date = new Date(timestamp * 1000);
		const now = new Date();
		const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
		const dateStart = new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime();
		const days = Math.round((todayStart - dateStart) / (1000 * 60 * 60 * 24));

		if (days === 0) return 'Today';
		if (days === 1) return 'Yesterday';
		if (days > 1 && days < 7) return `${days} days ago`;
		return date.toLocaleDateString();
	}

	function formatTime(timestamp: number) {
		return new Date(timestamp * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
	}

	function formatSessionDuration(item: any): string {
		if (!item.activity_tracked) return 'Legacy (untracked)';
		const seconds = Math.max(0, Number(item.active_seconds) || 0);
		if (seconds < 60) return `${seconds}s`;
		const minutes = Math.floor(seconds / 60);
		if (minutes < 60) return `${minutes}m`;
		const hours = Math.floor(minutes / 60);
		const remainingMinutes = minutes % 60;
		return `${hours}h ${remainingMinutes}m`;
	}

	function groupByDate(items: any[]) {
		const groups: Record<string, any[]> = {};
		for (const item of items) {
			const key = formatDate(item.started_at);
			if (!groups[key]) {
				groups[key] = [];
			}
			groups[key].push(item);
		}
		return groups;
	}
</script>

<div class="space-y-5">
	<div class="flex flex-wrap items-end justify-between gap-3">
		<div>
			<h1 class="text-[1.375rem] font-bold text-[var(--color-surface-text)]">Reading History</h1>
			<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">
				{#if !loading && total > 0}
					Showing {history.length} of {total} {total === 1 ? 'session' : 'sessions'}
				{:else}
					Your recent reading and listening sessions
				{/if}
			</p>
		</div>
	</div>

	<!-- Filters -->
	<div class="flex flex-col gap-2.5 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-3.5 sm:flex-row sm:flex-wrap sm:items-center">
		<div class="relative min-w-0 flex-1 sm:min-w-[14rem]">
			<svg class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--color-surface-text-muted)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
				<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z"></path>
			</svg>
			<input
				type="search"
				bind:value={searchQuery}
				oninput={handleSearchInput}
				placeholder="Filter by book title..."
				class="h-9 w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] pl-9 pr-3 text-sm text-[var(--color-surface-text)] placeholder-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
			/>
		</div>
		<select
			bind:value={readerType}
			onchange={() => fetchHistory(false)}
			aria-label="Filter by reader"
			class="h-9 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
		>
			<option value="">All readers</option>
			<option value="epub">eBook Reader</option>
			<option value="pdf">PDF Reader</option>
			<option value="cbx">Comic Reader</option>
			<option value="speed">Speed Reader</option>
			<option value="audio">Audio Player</option>
		</select>
		<select
			bind:value={daysRange}
			onchange={() => fetchHistory(false)}
			aria-label="Filter by time range"
			class="h-9 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
		>
			<option value="7">Last 7 days</option>
			<option value="30">Last 30 days</option>
			<option value="90">Last 90 days</option>
			<option value="all">All time</option>
		</select>
		{#if hasCustomFilters}
			<button
				type="button"
				onclick={resetFilters}
				class="h-9 rounded-lg border border-[var(--color-surface-border)] px-3 text-sm text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
			>
				Reset
			</button>
		{/if}
	</div>

	{#if loading}
		<div class="flex justify-center py-12">
			<div class="h-10 w-10 animate-spin rounded-full border-b-2 border-[var(--color-primary-500)]"></div>
		</div>
	{:else if error}
		<div class="rounded-lg border border-red-500/30 bg-[var(--color-surface-overlay)] py-12 text-center">
			<p class="text-red-400">{error}</p>
			<button
				type="button"
				onclick={() => fetchHistory(false)}
				class="mt-4 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-4 py-2 text-sm font-medium text-[var(--color-surface-text)] hover:bg-[var(--color-surface-600)]"
			>
				Retry
			</button>
		</div>
	{:else if history.length === 0}
		<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] py-16 text-center">
			<svg class="mx-auto mb-3 h-12 w-12 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
				<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z"></path>
			</svg>
			<h3 class="mb-1 text-base font-medium text-[var(--color-surface-text)]">
				{hasCustomFilters ? 'No matching sessions' : 'No reading history'}
			</h3>
			<p class="text-sm text-[var(--color-surface-text-muted)]">
				{hasCustomFilters ? 'Try broadening your search, reader filter, or time range.' : 'Start reading to see your history here.'}
			</p>
		</div>
	{:else}
		<div class="space-y-5">
			{#each Object.entries(groupByDate(history)) as [date, items]}
				<section class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
					<div class="flex items-center justify-between gap-2 border-b border-[var(--color-surface-border)] bg-[var(--color-surface-base)]/30 px-5 py-2.5">
						<h2 class="text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">{date}</h2>
						<span class="text-xs tabular-nums text-[var(--color-surface-text-muted)]">
							{items.length} {items.length === 1 ? 'session' : 'sessions'}
						</span>
					</div>
					<div class="divide-y divide-[var(--color-surface-border)]">
						{#each items as item (item.session_id)}
							<div class="settings-list-row px-5 py-3.5">
								<div class="flex items-start gap-3.5">
									<div class="settings-list-row-content flex min-w-0 flex-1 items-start gap-3.5">
										<BookCoverFrame
											src={item.cover_path ? getCoverThumbUrl(item.book_id, 'small') : null}
											alt={item.title}
											placeholderKind={item.reader_type === 'audio' ? 'audio' : 'book'}
											frameClass="h-20 w-14 flex-shrink-0 rounded"
											placeholderSize="sm"
										/>
										<div class="min-w-0 flex-1">
											<a href="/book/{item.book_id}" class="block truncate font-medium text-[var(--color-surface-text)] transition-colors hover:text-[var(--color-primary-400)]">{item.title || 'Untitled'}</a>
											<div class="mt-1 flex flex-wrap items-center gap-2">
												<span class="text-xs text-[var(--color-surface-text-muted)]">
													{formatTime(item.started_at)} → {item.ended_at ? formatTime(item.ended_at) : 'In progress'}
												</span>
												<span class="text-[var(--color-surface-600)]">·</span>
												<span class="text-xs text-[var(--color-primary-400)]">
													{formatSessionDuration(item)}{item.activity_tracked ? ' active' : ''}
												</span>
												<span class="passive-status-indicator">
													{formatReaderLabel(item.reader_type)}
												</span>
											</div>
											{#if item.percent > 0}
												<div class="mt-2.5 flex items-center gap-3">
													<div class="h-1.5 flex-1 rounded-full bg-[var(--color-surface-base)]">
														<div class="h-1.5 rounded-full bg-[var(--color-primary-500)]" style="width: {Math.min(100, item.percent)}%"></div>
													</div>
													<span class="text-xs tabular-nums text-[var(--color-surface-text-muted)]">{formatProgressLabel(item.percent)}</span>
												</div>
											{/if}
										</div>
									</div>
									<div class="settings-list-row-actions flex-shrink-0">
										<button
											type="button"
											onclick={() => deleteHistoryItem(item)}
											class="rounded-md p-1.5 text-[var(--color-surface-text-muted)] transition-colors hover:bg-red-500/10 hover:text-red-400"
											title="Delete reading session"
											aria-label="Delete reading session"
										>
											<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
												<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
											</svg>
										</button>
									</div>
								</div>
							</div>
						{/each}
					</div>
				</section>
			{/each}

			{#if hasMore}
				<div class="flex justify-center pt-2">
					<button
						type="button"
						onclick={() => fetchHistory(true)}
						disabled={loadingMore}
						class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-5 py-2 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] disabled:opacity-50"
					>
						{loadingMore ? 'Loading...' : `Load more (${total - history.length} remaining)`}
					</button>
				</div>
			{/if}
		</div>
	{/if}
</div>
