<script lang="ts">
	import { onMount } from 'svelte';
	import { parseAuthors } from '$lib/utils/metadata-edit';
	import { getFormatDisplayLabel } from '$lib/utils/book-formats';

	interface SuppressedItem {
		id: number;
		library_id: number;
		library_name: string;
		path: string;
		file_name: string;
		file_hash: string;
		file_size: number;
		book_title: string;
		book_authors: string;
		format: string;
		reason: string;
		created_at: number;
	}

	interface Props {
		libraries?: Array<{ id: number; name: string }>;
		onScanLibraries?: () => void;
	}

	let { libraries = [], onScanLibraries }: Props = $props();

	let items = $state<SuppressedItem[]>([]);
	let loading = $state(true);
	let busy = $state(false);
	let expanded = $state(false);
	let selectedIds = $state<Set<number>>(new Set());
	let libraryFilter = $state<string>('');
	let searchQuery = $state('');
	let feedbackMessage = $state('');
	let errorMessage = $state('');

	let filteredItems = $derived.by(() => {
		const q = searchQuery.trim().toLowerCase();
		return items.filter((item) => {
			if (libraryFilter && String(item.library_id) !== libraryFilter) return false;
			if (!q) return true;
			const authors = parseAuthors(item.book_authors || '[]').join(' ').toLowerCase();
			return (
				(item.book_title || '').toLowerCase().includes(q) ||
				authors.includes(q) ||
				(item.file_name || '').toLowerCase().includes(q) ||
				(item.path || '').toLowerCase().includes(q) ||
				(item.format || '').toLowerCase().includes(q)
			);
		});
	});

	let allFilteredSelected = $derived(
		filteredItems.length > 0 && filteredItems.every((item) => selectedIds.has(item.id))
	);
	let selectedFilteredCount = $derived(
		filteredItems.filter((item) => selectedIds.has(item.id)).length
	);

	export async function refresh() {
		loading = true;
		errorMessage = '';
		try {
			const res = await fetch('/api/suppressed-books', { cache: 'no-store' });
			if (!res.ok) {
				throw new Error(`Failed to load removed books (${res.status})`);
			}
			const data = await res.json();
			items = Array.isArray(data) ? data : [];
			if (items.length > 0) expanded = true;
			const validIds = new Set(items.map((item) => item.id));
			selectedIds = new Set([...selectedIds].filter((id) => validIds.has(id)));
		} catch (error) {
			console.error('Failed to load removed books:', error);
			errorMessage = 'Unable to load removed books.';
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void refresh();
	});

	function toggleSelect(id: number) {
		const next = new Set(selectedIds);
		if (next.has(id)) next.delete(id);
		else next.add(id);
		selectedIds = next;
	}

	function toggleSelectAll() {
		if (allFilteredSelected) {
			const next = new Set(selectedIds);
			for (const item of filteredItems) next.delete(item.id);
			selectedIds = next;
		} else {
			const next = new Set(selectedIds);
			for (const item of filteredItems) next.add(item.id);
			selectedIds = next;
		}
	}

	async function allowSingle(item: SuppressedItem) {
		if (busy) return;
		busy = true;
		errorMessage = '';
		feedbackMessage = '';
		try {
			const res = await fetch(`/api/suppressed-books/${item.id}`, { method: 'DELETE' });
			if (!res.ok) throw new Error(await res.text());
			items = items.filter((entry) => entry.id !== item.id);
			const next = new Set(selectedIds);
			next.delete(item.id);
			selectedIds = next;
			feedbackMessage = `Allowed "${item.book_title || item.file_name}" to be re-imported on the next scan.`;
		} catch (error) {
			console.error('Failed to allow removed book:', error);
			errorMessage = 'Failed to allow this book.';
		} finally {
			busy = false;
		}
	}

	async function allowSelected() {
		const ids = filteredItems.filter((item) => selectedIds.has(item.id)).map((item) => item.id);
		if (ids.length === 0 || busy) return;
		busy = true;
		errorMessage = '';
		feedbackMessage = '';
		try {
			const res = await fetch('/api/suppressed-books/allow', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ ids })
			});
			if (!res.ok) throw new Error(await res.text());
			const idSet = new Set(ids);
			items = items.filter((entry) => !idSet.has(entry.id));
			selectedIds = new Set([...selectedIds].filter((id) => !idSet.has(id)));
			feedbackMessage = `Allowed ${ids.length} ${ids.length === 1 ? 'book' : 'books'} to be re-imported on the next scan.`;
		} catch (error) {
			console.error('Failed to allow selected removed books:', error);
			errorMessage = 'Failed to allow selected books.';
		} finally {
			busy = false;
		}
	}

	function formatRemovedDate(timestamp: number): string {
		if (!timestamp) return '';
		return new Date(timestamp * 1000).toLocaleDateString('en-US', {
			month: 'short',
			day: 'numeric',
			year: 'numeric'
		});
	}

	function formatBytes(bytes: number): string {
		if (!bytes || bytes <= 0) return '';
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
	}
</script>

<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
	<div class="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 {expanded || feedbackMessage || errorMessage ? 'border-b border-[var(--color-surface-border)]' : ''}">
		<div class="flex min-w-0 items-center gap-3">
			<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
				<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M18.364 18.364A9 9 0 005.636 5.636m12.728 12.728A9 9 0 015.636 5.636m12.728 12.728L5.636 5.636"></path>
				</svg>
			</div>
			<div class="min-w-0 space-y-0.5">
				<div class="flex items-center gap-2">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Removed Books</h2>
					<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-xs font-medium text-[var(--color-surface-text-muted)]">
						{#if loading}…{:else}{items.length} blocked{/if}
					</span>
				</div>
				<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">
					Books deleted with re-import prevention are skipped on scans until allowed again.
				</p>
			</div>
		</div>
		{#if !loading && items.length > 0}
			<button
				type="button"
				onclick={() => (expanded = !expanded)}
				class="rounded-lg border border-[var(--color-surface-border)] px-3 py-1.5 text-xs font-medium text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
			>
				{expanded ? 'Hide list' : 'Manage'}
			</button>
		{/if}
	</div>

	{#if feedbackMessage || errorMessage || (expanded && items.length > 0)}
		<div class="p-5">
			{#if feedbackMessage}
				<div class="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-emerald-500/35 bg-emerald-500/10 px-3.5 py-2.5 text-sm text-emerald-300">
					<span>{feedbackMessage}</span>
					{#if onScanLibraries}
						<button
							type="button"
							onclick={onScanLibraries}
							class="rounded-md border border-emerald-400/40 bg-emerald-500/15 px-2.5 py-1 text-xs font-semibold text-emerald-200 transition-colors hover:bg-emerald-500/25"
						>
							Scan Libraries
						</button>
					{/if}
				</div>
			{/if}

			{#if errorMessage}
				<div class="mb-4 rounded-lg border border-red-500/35 bg-red-500/10 px-3.5 py-2.5 text-sm text-red-300">
					{errorMessage}
				</div>
			{/if}

			{#if expanded && items.length > 0}
				<div class="mb-3 flex flex-wrap items-center gap-2">
					<input
						type="search"
						bind:value={searchQuery}
						placeholder="Filter by title, author, or filename..."
						class="min-w-[12rem] flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none"
					/>
					{#if libraries.length > 1}
						<select
							bind:value={libraryFilter}
							aria-label="Filter by library"
							class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:border-[var(--color-primary-500)] focus:outline-none"
						>
							<option value="">All libraries</option>
							{#each libraries as lib}
								<option value={String(lib.id)}>{lib.name}</option>
							{/each}
						</select>
					{/if}
				</div>

				<div class="mb-2 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2">
					<label class="inline-flex cursor-pointer items-center gap-2 text-xs font-medium text-[var(--color-surface-text)]">
						<input
							type="checkbox"
							checked={allFilteredSelected}
							onchange={toggleSelectAll}
							disabled={filteredItems.length === 0 || busy}
							class="h-4 w-4 rounded accent-[var(--color-primary-500)]"
						/>
						<span>
							{selectedFilteredCount > 0 ? `${selectedFilteredCount} selected` : `Select all (${filteredItems.length})`}
						</span>
					</label>
					<button
						type="button"
						onclick={allowSelected}
						disabled={selectedFilteredCount === 0 || busy}
						class="accent-action rounded-lg px-3 py-1.5 text-xs font-semibold transition-colors focus-visible:outline-2 disabled:cursor-not-allowed disabled:opacity-45"
					>
						{busy ? 'Updating...' : `Allow Selected${selectedFilteredCount > 0 ? ` (${selectedFilteredCount})` : ''}`}
					</button>
				</div>

				{#if filteredItems.length === 0}
					<p class="py-4 text-center text-sm text-[var(--color-surface-text-muted)]">No matching removed books.</p>
				{:else}
					<div class="max-h-96 divide-y divide-[var(--color-surface-border)] overflow-y-auto rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)]">
						{#each filteredItems as item (item.id)}
							{@const authors = parseAuthors(item.book_authors || '[]').join(', ')}
							{@const checked = selectedIds.has(item.id)}
							<div class="flex items-center gap-3 px-3.5 py-2.5 transition-colors hover:bg-[var(--color-surface-overlay)]/60">
								<input
									type="checkbox"
									{checked}
									onchange={() => toggleSelect(item.id)}
									disabled={busy}
									aria-label={`Select ${item.book_title || item.file_name}`}
									class="h-4 w-4 shrink-0 rounded accent-[var(--color-primary-500)]"
								/>
								<div class="min-w-0 flex-1">
									<div class="flex flex-wrap items-center gap-1.5">
										<span class="truncate text-sm font-medium text-[var(--color-surface-text)]">
											{item.book_title || item.file_name}
										</span>
										{#if item.format}
											<span class="rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">
												{getFormatDisplayLabel(item.format)}
											</span>
										{/if}
										{#if item.library_name}
											<span class="rounded bg-[var(--color-primary-500)]/15 px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-primary-300)]">
												{item.library_name}
											</span>
										{/if}
									</div>
									<div class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-[var(--color-surface-text-muted)]">
										{#if authors}
											<span class="truncate">{authors}</span>
											<span>&bull;</span>
										{/if}
										<span class="truncate font-mono" title={item.path}>{item.file_name || item.path}</span>
										{#if item.file_size > 0}
											<span>&bull;</span>
											<span>{formatBytes(item.file_size)}</span>
										{/if}
										{#if item.created_at}
											<span>&bull;</span>
											<span>Removed {formatRemovedDate(item.created_at)}</span>
										{/if}
									</div>
								</div>
								<button
									type="button"
									onclick={() => void allowSingle(item)}
									disabled={busy}
									class="shrink-0 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-2.5 py-1.5 text-xs font-medium text-[var(--color-surface-text)] transition-colors hover:bg-[var(--color-surface-600)] disabled:opacity-50"
								>
									Allow
								</button>
							</div>
						{/each}
					</div>
				{/if}
			{/if}
		</div>
	{/if}
</div>
