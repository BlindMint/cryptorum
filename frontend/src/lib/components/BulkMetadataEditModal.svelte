<script lang="ts">
	import { onMount, onDestroy, tick } from 'svelte';
	import AutocompleteInput from '$lib/components/AutocompleteInput.svelte';
	import { appActivity } from '$lib/stores';
	import { addMetadataSuggestions, refreshMetadataSuggestions } from '$lib/stores/metadataSuggestions';
	import { confirmBulkAction } from '$lib/utils/bulk-confirm';
	import { metadataStatusOptions, removeAuthorRow, ratingStars, setAuthorRowValue } from '$lib/utils/metadata-edit';
	import { bulkFields, bulkLabels, bulkModeLabels, newBulkDrafts, buildBulkOperations, bulkDraftError, displayBulkValue, moveBulkBook,
		type BulkField, type BulkPreview } from '$lib/utils/bulk-metadata';

	interface Props {
		bookIds: number[]; filterParams?: Record<string, unknown> | null; selectionCount?: number;
		onClose: () => void; onSaved?: (job?: any) => void;
	}
	let { bookIds, filterParams = null, selectionCount = bookIds.length, onClose, onSaved }: Props = $props();
	let drafts = $state(newBulkDrafts());
	let context = $state<BulkPreview | null>(null);
	let preview = $state<BulkPreview | null>(null);
	let previewKey = $state('');
	let orderedIds = $state<number[]>([]);
	let sequenceStart = $state(1);
	let sequenceIncrement = $state(1);
	let draggingId: number | null = null;
	let loading = $state(true);
	let reviewing = $state(false);
	let saving = $state(false);
	let error = $state('');
	let queuedMessage = $state('');
	let queuedJobId = $state<number | null>(null);
	let queuedJob = $state<{ status: string; total_items: number; completed_items: number; failed_items: number } | null>(null);
	let jobTimer: ReturnType<typeof setTimeout> | undefined;
	let jobController: AbortController | undefined;
	let previewLimit = $state(30);
	let orderLimit = $state(30);
	let hoveredRating = $state(0);
	let controller: AbortController | undefined;
	let generation = 0;
	let closed = false;
	let modalElement = $state<HTMLDivElement>();
	const operations = $derived(buildBulkOperations(drafts));
	const formFields: BulkField[] = ['authors', 'publisher', 'language', 'series', 'series_number', 'tags', 'status', 'rating'];
	const activeFields = $derived(bulkFields.filter(field => !!operations[field]));
	const draftError = $derived(bulkDraftError(drafts, sequenceStart, sequenceIncrement));
	const request = $derived({ book_ids: orderedIds, operations, ...(operations.series_number?.mode === 'sequence' ? { sequence: { start: sequenceStart, increment: sequenceIncrement, order: orderedIds } } : {}) });
	const requestKey = $derived(JSON.stringify(request));
	const currentPreview = $derived(previewKey === requestKey ? preview : null);
	const selectionTotal = $derived(context?.total ?? selectionCount);
	const booksById = $derived(new Map((context?.books ?? []).map(book => [book.id, book])));

	async function responseError(response: Response): Promise<string> {
		const text = await response.text();
		try { const data = JSON.parse(text); return data.error || data.message || text; } catch { return text || 'The request failed. Try again.'; }
	}
	async function loadContext() {
		loading = true; error = '';
		controller?.abort(); controller = new AbortController();
		try {
			const response = await fetch('/api/books/bulk-metadata/preview', {
				method: 'POST', headers: { 'Content-Type': 'application/json' }, signal: controller.signal,
				body: JSON.stringify(filterParams ? { filter: filterParams } : { book_ids: bookIds })
			});
			if (!response.ok) throw new Error(await responseError(response));
			const data: BulkPreview = await response.json();
			if (closed) return;
			context = data;
			orderedIds = [...data.books].sort((a, b) => (a.before.series_number || Infinity) - (b.before.series_number || Infinity) || a.title.localeCompare(b.title, undefined, { numeric: true }) || a.id - b.id).map(book => book.id);
			preview = null; previewKey = '';
			await tick();
			modalElement?.querySelector<HTMLInputElement>('#bulk-author-0')?.focus();
		} catch (reason) {
			if (!closed && !(reason instanceof DOMException && reason.name === 'AbortError')) error = reason instanceof Error ? reason.message : 'Could not load the selected books.';
		} finally { loading = false; }
	}
	onMount(() => { const previous = document.activeElement as HTMLElement; modalElement?.focus(); void loadContext(); return () => { if (previous?.isConnected) previous.focus(); }; });
	onDestroy(() => { closed = true; generation++; controller?.abort(); clearTimeout(jobTimer); jobController?.abort(); });

	async function trackJob(id: number) {
		clearTimeout(jobTimer);
		jobController?.abort(); jobController = new AbortController();
		try {
			const response = await fetch(`/api/jobs/${id}?summary=1`, { cache: 'no-store', signal: jobController.signal });
			if (!response.ok) throw new Error();
			const job = await response.json();
			if (closed || queuedJobId !== id) return;
			queuedJob = job;
			if (['completed', 'failed', 'cancelled', 'interrupted'].includes(job.status)) {
				void refreshMetadataSuggestions();
				const latest = await fetch('/api/books/bulk-metadata/preview', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ book_ids: orderedIds }), signal: jobController.signal });
				if (latest.ok) { const values = await latest.json(); if (!closed && queuedJobId === id) { context = values; preview = null; previewKey = ''; } }
				return;
			}
		} catch { if (closed || queuedJobId !== id) return; }
		if (!closed && queuedJobId === id) jobTimer = setTimeout(() => void trackJob(id), 2000);
	}

	async function review(): Promise<BulkPreview | null> {
		if (draftError || activeFields.length === 0) return null;
		const token = ++generation;
		const key = requestKey;
		reviewing = true; error = '';
		controller?.abort(); controller = new AbortController();
		try {
			const response = await fetch('/api/books/bulk-metadata/preview', {
				method: 'POST', headers: { 'Content-Type': 'application/json' }, signal: controller.signal, body: key
			});
			if (!response.ok) throw new Error(await responseError(response));
			const data: BulkPreview = await response.json();
			if (closed || token !== generation || requestKey !== key) return null;
			preview = data; previewKey = key; previewLimit = 30;
			return data;
		} catch (reason) {
			if (!closed && token === generation && !(reason instanceof DOMException && reason.name === 'AbortError')) error = reason instanceof Error ? reason.message : 'Could not preview changes.';
			return null;
		} finally { if (token === generation) reviewing = false; }
	}
	function commonText(field: BulkField): string {
		const common = context?.common[field];
		if (!common) return 'Loading current values…';
		if (common.empty === selectionTotal && field !== 'status') return 'Currently empty on all selected books';
		if (common.mixed) return `Multiple values across selected books${common.empty ? ` · ${common.empty} empty` : ''}`;
		const value = common.value;
		const text = Array.isArray(value) ? value.join(', ') : field === 'rating' ? `${Number(value) / 2} stars` : field === 'status' ? metadataStatusOptions.find(option => option.value === value)?.label : String(value || 'Empty');
		return `Current: ${text}`;
	}
	function hasDraft(field: BulkField) {
		const draft = drafts[field];
		return !!operations[field] || !!draft.text || !!draft.removeText || draft.values.some(value => value.trim()) || !!draft.rating || !!draft.clear || draft.mode !== newBulkDrafts()[field].mode;
	}
	function reset(field: BulkField) { drafts[field] = newBulkDrafts()[field]; if (field === 'rating') hoveredRating = 0; }
	function summary(field: BulkField): string {
		const op = operations[field]; if (!op) return '';
		if (op.mode === 'modify') return `Add: ${op.values?.join(', ')}; Remove: ${op.remove?.join(', ')}`;
		if (op.mode === 'sequence') return `Number sequentially from ${sequenceStart}, increment ${sequenceIncrement}`;
		return `${bulkModeLabels[op.mode]}${op.mode === 'clear' ? '' : `: ${op.values?.join(', ') || (field === 'rating' ? `${drafts.rating.rating} stars` : field === 'status' ? metadataStatusOptions.find(option => option.value === op.value)?.label : op.value)}`}`;
	}
	function move(id: number, delta: number) {
		const index = orderedIds.indexOf(id), target = orderedIds[index + delta];
		if (target !== undefined) orderedIds = moveBulkBook(orderedIds, id, target);
	}
	function sortOrder(by: 'title' | 'number') {
		orderedIds = [...orderedIds].sort((left, right) => {
			const a = booksById.get(left)!, b = booksById.get(right)!;
			return (by === 'number' ? (a.before.series_number || Infinity) - (b.before.series_number || Infinity) : 0) || a.title.localeCompare(b.title, undefined, { numeric: true }) || a.id - b.id;
		});
	}
	function close() { if (!saving) onClose(); }
	function dialogKeydown(event: KeyboardEvent) {
		if (event.key === 'Escape' && !event.defaultPrevented) { event.stopPropagation(); close(); }
		if (event.key !== 'Tab' || !modalElement) return;
		const focusable = [...modalElement.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled),select:not(:disabled),a[href],summary')].filter(node => node.getClientRects().length && !node.closest('[inert]'));
		const first = focusable[0], last = focusable.at(-1);
		const outside = !modalElement.contains(document.activeElement);
		if (event.shiftKey && (document.activeElement === first || document.activeElement === modalElement || outside)) { event.preventDefault(); last?.focus(); }
		else if (!event.shiftKey && (document.activeElement === last || document.activeElement === modalElement || outside)) { event.preventDefault(); first?.focus(); }
	}
	async function save(closeAfter: boolean) {
		if (saving || reviewing || loading || draftError || activeFields.length === 0) return;
		saving = true; error = ''; queuedMessage = '';
		try {
			const reviewed = currentPreview ?? await review();
			if (!reviewed || closed) return;
			if (reviewed.changed_count === 0) { error = 'These operations leave every selected book unchanged.'; return; }
			if (!confirmBulkAction({ action: 'update metadata for', count: reviewed.changed_count })) return;
			const expected = Object.fromEntries(reviewed.books.map(book => [book.id, book.fingerprint]));
			const pendingJob = appActivity.startPendingJob({ job_type: 'bulk_metadata_update', title: `Bulk metadata update (${selectionTotal} books)`, total_items: selectionTotal });
			let job: any;
			try {
				const response = await fetch('/api/books/bulk-metadata', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...request, expected }) });
				if (!response.ok) throw new Error(await responseError(response));
				job = await response.json();
				appActivity.confirmPendingJob(pendingJob, job);
			} catch (reason) { appActivity.failPendingJob(pendingJob, 'Unable to queue bulk metadata update.'); throw reason; }
			addMetadataSuggestions({ authors: operations.authors?.mode !== 'remove' ? operations.authors?.values ?? [] : [], tags: operations.tags?.mode !== 'remove' ? operations.tags?.values ?? [] : [] });
			queuedJobId = job.id; queuedJob = job;
			void trackJob(job.id);
			queuedMessage = `Queued changes for ${reviewed.changed_count} of ${selectionTotal} books. Each book is processed separately; view the job for progress and any failures.`;
			drafts = newBulkDrafts(); preview = null; previewKey = '';
			await appActivity.refresh();
			onSaved?.(job);
			void refreshMetadataSuggestions();
			if (closeAfter) onClose();
		} catch (reason) { error = reason instanceof Error ? reason.message : 'Failed to queue metadata changes.'; }
		finally { saving = false; }
	}
</script>

<div class="fixed inset-0 z-[11000] flex items-center justify-center bg-black/60 p-3 backdrop-blur-sm sm:p-4" role="presentation">
	<div bind:this={modalElement} role="dialog" aria-modal="true" aria-labelledby="bulk-metadata-title" tabindex="-1" onkeydown={dialogKeydown} class="modal flex max-h-[92dvh] w-full max-w-4xl flex-col overflow-hidden rounded-xl border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] shadow-2xl">
		<header class="flex items-start justify-between gap-4 border-b border-[var(--color-surface-border)] px-5 py-4">
			<div><h2 id="bulk-metadata-title" class="text-lg font-semibold text-[var(--color-surface-text)]">Edit Metadata in Bulk</h2>
				<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">{filterParams ? `All ${selectionTotal} matching books` : `${selectionTotal} selected books`}. Blank fields leave existing metadata unchanged. Use Clear to erase a value.</p></div>
			<button type="button" onclick={close} disabled={saving} class="secondary rounded-lg px-3 py-2" aria-label="Close bulk metadata editor">✕</button>
		</header>
		<div class="min-h-0 flex-1 space-y-5 overflow-y-auto p-5" inert={saving}>
			{#if loading}<p class="text-sm text-[var(--color-surface-text-muted)]" role="status">Loading metadata for the full selection…</p>
			{:else if !context}<button type="button" class="accent-action rounded-lg px-3 py-2" onclick={loadContext}>Retry loading selection</button>
			{:else}
				<div class="space-y-4">
					{#each formFields as field}
						{@const draft = drafts[field]}
						<div class="metadata-row">
							<div class="pt-2 text-sm font-medium text-[var(--color-surface-text)]">
								{#if field === 'status' || field === 'rating'}<span id={`bulk-label-${field}`}>{bulkLabels[field]}</span>
								{:else}<label for={field === 'authors' ? 'bulk-author-0' : field === 'series_number' ? 'bulk-series-number' : `bulk-${field}`}>{field === 'tags' ? 'Add tags' : bulkLabels[field]}</label>{/if}
							</div>
							<div class="metadata-controls min-w-0">
								<fieldset disabled={!!draft.clear && field !== 'tags'} class="min-w-0 space-y-2 disabled:opacity-50" aria-label={`${bulkLabels[field]} value`}>
									{#if field === 'authors'}
										{#each draft.values as value, index}
											<div class="flex items-center gap-2">
												<div class="min-w-0 flex-1"><AutocompleteInput id={`bulk-author-${index}`} bind:value={drafts.authors.values[index]} field="authors" multiple={false} placeholder="Author name" onchange={(value) => drafts.authors.values = setAuthorRowValue(drafts.authors.values, index, value)} /></div>
												<button type="button" class="secondary rounded-md px-2 py-2" aria-label={`Remove author row ${index + 1}`} onclick={() => drafts.authors.values = removeAuthorRow(drafts.authors.values, index)}>✕</button>
											</div>
										{/each}
										<button type="button" class="secondary rounded-md px-3 py-1.5 text-xs" onclick={() => drafts.authors.values = [...drafts.authors.values, '']}>Add author row</button>
									{:else if field === 'tags'}
										<AutocompleteInput id="bulk-tags" bind:value={drafts.tags.text} field="tags" multiple={true} placeholder="Tags to add, separated by commas" onchange={(value) => drafts.tags.text = value} />
									{:else if field === 'status'}
										<div class="flex flex-wrap gap-2" role="group" aria-labelledby="bulk-label-status">
											<button type="button" class:accent-action={!draft.text} class:secondary={!!draft.text} class="rounded-lg px-3 py-2 text-sm focus-visible:outline-2" aria-pressed={!draft.text} onclick={() => reset('status')}>Unchanged</button>
											{#each metadataStatusOptions as option}<button type="button" class:accent-action={draft.text === option.value} class:secondary={draft.text !== option.value} class="rounded-lg px-3 py-2 text-sm focus-visible:outline-2" aria-pressed={draft.text === option.value} onclick={() => drafts.status.text = option.value}>{option.label}</button>{/each}
										</div>
									{:else if field === 'rating'}
										<div class="flex gap-1" role="group" aria-labelledby="bulk-label-rating" onmouseleave={() => hoveredRating = 0}>
											{#each ratingStars as star}<button type="button" aria-label={`Set rating to ${star} stars`} aria-pressed={draft.rating === star} class="rating-star rounded text-2xl focus-visible:outline-2" class:filled={star <= (hoveredRating || draft.rating)} onmouseenter={() => hoveredRating = star} onfocus={() => hoveredRating = star} onblur={() => hoveredRating = 0} onclick={() => drafts.rating.rating = star}>★</button>{/each}
										</div>
									{:else if field === 'series_number'}
										<input id="bulk-series-number" disabled={draft.mode === 'sequence'} bind:value={drafts.series_number.text} placeholder="Number or Roman numeral" class="value-input w-full rounded px-3 py-2 disabled:opacity-50" />
										{#if draft.mode === 'sequence'}<div class="flex flex-wrap gap-3">
											<label class="min-w-0 flex-1 text-xs text-[var(--color-surface-text-muted)]">Start<input aria-label="Starting series number" type="number" min="0" step="any" bind:value={sequenceStart} class="value-input mt-1 w-full rounded px-3 py-2" /></label>
											<label class="min-w-0 flex-1 text-xs text-[var(--color-surface-text-muted)]">Increment<input aria-label="Series increment" type="number" min="0.001" step="any" bind:value={sequenceIncrement} class="value-input mt-1 w-full rounded px-3 py-2" /></label>
										</div>{/if}
									{:else}
										<AutocompleteInput id={`bulk-${field}`} bind:value={drafts[field].text} field={field === 'publisher' ? 'publishers' : field === 'language' ? 'languages' : 'series'} multiple={false} placeholder={bulkLabels[field]} onchange={(value) => drafts[field].text = value} />
									{/if}
								</fieldset>
								<div class="metadata-options flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-[var(--color-surface-text-muted)]">
									{#if field === 'authors'}
										<label class="inline-flex items-center gap-2"><input id="bulk-add-authors" type="checkbox" disabled={draft.clear || draft.mode === 'remove'} checked={draft.mode === 'add'} onchange={(event) => drafts.authors.mode = event.currentTarget.checked ? 'add' : 'replace'} />Add to existing authors</label>
									{:else if field === 'publisher' || field === 'language' || field === 'series'}
										<label class="inline-flex items-center gap-2"><input id={`bulk-fill-${field}`} aria-label={`Only fill missing ${bulkLabels[field].toLowerCase()}`} type="checkbox" disabled={draft.clear} checked={draft.mode === 'fill-missing'} onchange={(event) => drafts[field].mode = event.currentTarget.checked ? 'fill-missing' : 'set'} />Only fill missing</label>
									{:else if field === 'series_number'}
										<label class="inline-flex items-center gap-2"><input id="bulk-sequence" type="checkbox" disabled={draft.clear} checked={draft.mode === 'sequence'} onchange={(event) => drafts.series_number.mode = event.currentTarget.checked ? 'sequence' : 'set'} />Number sequentially</label>
									{/if}
									{#if field !== 'status'}<label class="inline-flex items-center gap-2"><input id={`bulk-clear-${field}`} aria-label={field === 'tags' ? 'Clear existing tags before adding' : `Clear ${bulkLabels[field].toLowerCase()}`} type="checkbox" bind:checked={drafts[field].clear} />{field === 'tags' ? 'Clear existing tags before adding' : field === 'rating' ? 'Clear rating' : 'Clear'}</label>{/if}
									{#if field !== 'status'}<button type="button" class="text-[var(--color-primary-400)] underline disabled:opacity-50" disabled={!hasDraft(field)} onclick={() => reset(field)} aria-label={`Reset ${bulkLabels[field]} to unchanged`}>Reset</button>{/if}
									{#if field === 'authors'}<label class="inline-flex w-full items-center gap-2"><input type="checkbox" disabled={draft.clear} checked={draft.mode === 'remove'} onchange={(event) => drafts.authors.mode = event.currentTarget.checked ? 'remove' : 'replace'} />Remove listed authors instead</label>{/if}
								</div>
								{#if field === 'authors'}
									<p class="text-xs text-[var(--color-surface-text-muted)]">{draft.clear ? 'Clears authors on every selected book.' : draft.mode === 'add' ? 'Adds these authors while keeping existing authors.' : draft.mode === 'remove' ? 'Removes only the listed authors.' : 'Entered authors replace existing authors.'}</p>
								{:else if field === 'series'}<p class="text-xs text-[var(--color-surface-text-muted)]">Series numbers stay unchanged unless edited below.</p>
								{:else if field === 'status' && draft.text}<p class="text-xs text-[var(--color-surface-text-muted)]">Already Read marks 100% complete. Unread resets saved reading positions.</p>
								{:else if field === 'tags' && !draft.clear}<p class="text-xs text-[var(--color-surface-text-muted)]">Adds and removes tags in one save. If listed in both fields, the tag is kept.</p>{/if}
								<p class="break-words text-xs text-[var(--color-surface-text-muted)]">{commonText(field)}</p>
							</div>
						</div>
						{#if field === 'tags'}
							<div class="metadata-row">
								<label for="bulk-remove-tags" class="pt-2 text-sm font-medium text-[var(--color-surface-text)]">Remove tags</label>
								<fieldset disabled={!!draft.clear} class="min-w-0 disabled:opacity-50">
									<AutocompleteInput id="bulk-remove-tags" value={drafts.tags.removeText || ''} field="tags" multiple={true} placeholder="Tags to remove, separated by commas" onchange={(value) => drafts.tags.removeText = value} />
								</fieldset>
							</div>
						{/if}
					{/each}
				</div>
				{#if operations.series_number?.mode === 'sequence'}
					<section aria-label="Series numbering order" class="rounded-lg border border-[var(--color-surface-border)] p-3">
						<div class="mb-3 flex flex-wrap items-center justify-between gap-2"><h3 class="text-sm font-medium text-[var(--color-surface-text)]">Series numbering order</h3><div class="flex gap-2"><button type="button" class="secondary rounded px-2 py-1 text-xs" onclick={() => sortOrder('number')}>Sort by current number</button><button type="button" class="secondary rounded px-2 py-1 text-xs" onclick={() => sortOrder('title')}>Sort by title</button></div></div>
						<p class="mb-3 text-xs text-[var(--color-surface-text-muted)]">Drag books or use the arrows to reorder. This order applies to the full selection.</p>
						<ol class="max-h-72 space-y-1 overflow-auto">
							{#each orderedIds.slice(0, orderLimit) as id, index (id)}
								<li draggable="true" ondragstart={(event) => { draggingId = id; event.dataTransfer?.setData('text/plain', String(id)); }} ondragend={() => draggingId = null} ondragover={(event) => event.preventDefault()} ondrop={(event) => { event.preventDefault(); if (draggingId !== null) orderedIds = moveBulkBook(orderedIds, draggingId, id); draggingId = null; }} class="flex items-center gap-2 rounded border border-[var(--color-surface-border)] px-2 py-1.5 text-sm text-[var(--color-surface-text)]">
									<span class="w-12 shrink-0 tabular-nums">{Number.isFinite(sequenceStart + index * sequenceIncrement) ? Number((sequenceStart + index * sequenceIncrement).toPrecision(15)) : '—'}</span><span class="min-w-0 flex-1 truncate">{booksById.get(id)?.title || 'Untitled'}</span>
									<button type="button" class="secondary rounded px-2 py-1" disabled={index === 0} aria-label={`Move ${booksById.get(id)?.title || 'book'} up`} onclick={() => move(id, -1)}>↑</button><button type="button" class="secondary rounded px-2 py-1" disabled={index === orderedIds.length - 1} aria-label={`Move ${booksById.get(id)?.title || 'book'} down`} onclick={() => move(id, 1)}>↓</button>
								</li>
							{/each}
						</ol>
						{#if orderedIds.length > orderLimit}<button type="button" class="secondary mt-2 rounded px-3 py-1.5 text-xs" onclick={() => orderLimit += 50}>Show more books ({orderedIds.length - orderLimit} remaining)</button>{/if}
					</section>
				{/if}
				{#if activeFields.length > 0}
					<section aria-label="Pending metadata changes" class="rounded-lg border border-[var(--color-surface-border)] p-3">
						<h3 class="mb-2 text-sm font-medium text-[var(--color-surface-text)]">Pending changes</h3>
						<ul class="space-y-1 break-words text-sm text-[var(--color-surface-text-muted)]">{#each activeFields as field}<li><strong class="text-[var(--color-surface-text)]">{bulkLabels[field]}:</strong> {summary(field)}</li>{/each}</ul>
						<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Changed metadata fields are protected from automatic refreshes and saved in each book’s revision history.</p>
						<button type="button" class="secondary mt-3 rounded-lg px-3 py-2 text-sm" disabled={reviewing || !!draftError} onclick={() => review()}>{reviewing ? 'Reviewing…' : 'Review changes'}</button>
						{#if currentPreview}
							<p class="mt-3 text-sm text-[var(--color-surface-text)]" role="status">{currentPreview.changed_count} of {currentPreview.total} books will change.</p>
							<details class="mt-2"><summary class="cursor-pointer text-sm text-[var(--color-primary-400)]">Before and after</summary><div class="mt-3 space-y-3">
								{#each currentPreview.books.slice(0, previewLimit) as book (book.id)}<div class="rounded border border-[var(--color-surface-border)] p-2"><h4 class="text-sm font-medium text-[var(--color-surface-text)]">{book.title || 'Untitled'}</h4>
									{#if book.changes.length === 0}<p class="text-xs text-[var(--color-surface-text-muted)]">Unchanged</p>{:else}{#each book.changes as field}<div class="mt-1 break-words text-xs text-[var(--color-surface-text-muted)]"><strong>{bulkLabels[field]}:</strong> {displayBulkValue(field, book.before)} → <span class="text-[var(--color-surface-text)]">{displayBulkValue(field, book.after)}</span></div>{/each}{/if}
								</div>{/each}
								{#if currentPreview.total > previewLimit}<button type="button" class="secondary rounded px-3 py-2 text-xs" onclick={() => previewLimit += 50}>Show more results</button>{/if}
							</div></details>
						{:else if preview}<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Changes have been edited. Review again for an updated preview.</p>{/if}
					</section>
				{/if}
			{/if}
			{#if draftError}<p role="status" class="text-sm text-[var(--color-surface-text-muted)]">{draftError}</p>{/if}
			{#if error}<p role="alert" class="rounded-lg border border-red-400/40 bg-red-500/10 p-3 text-sm text-[var(--color-surface-text)]">{error}</p>{/if}
			{#if queuedMessage}<div role="status" class="rounded-lg border border-[var(--color-surface-border)] p-3 text-sm text-[var(--color-surface-text)]"><p>{queuedMessage}</p>{#if queuedJob}<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">Job #{queuedJobId} · {queuedJob.status} · {queuedJob.completed_items + queuedJob.failed_items} / {queuedJob.total_items} processed · {queuedJob.failed_items} failed</p>{/if}<a href="/settings?tab=jobs&job_id={queuedJobId}" class="mt-2 inline-block text-[var(--color-primary-400)] hover:underline">View job #{queuedJobId} and per-book results →</a></div>{/if}
		</div>
		<footer class="flex flex-wrap items-center justify-between gap-3 border-t border-[var(--color-surface-border)] px-5 py-4">
			<span class="text-xs text-[var(--color-surface-text-muted)]">{currentPreview ? `${currentPreview.changed_count} books will change` : `${activeFields.length} fields configured`}</span>
			<div class="flex flex-wrap gap-2"><button type="button" onclick={close} disabled={saving} class="secondary rounded-lg px-4 py-2 text-sm">Cancel</button>
				<button type="button" onclick={() => save(false)} disabled={saving || reviewing || loading || !context || activeFields.length === 0 || !!draftError || currentPreview?.changed_count === 0} class="secondary rounded-lg px-4 py-2 text-sm">{saving ? 'Queuing…' : 'Save'}</button>
				<button type="button" onclick={() => save(true)} disabled={saving || reviewing || loading || !context || activeFields.length === 0 || !!draftError || currentPreview?.changed_count === 0} class="accent-action rounded-lg px-4 py-2 text-sm focus-visible:outline-2">{saving ? 'Queuing…' : 'Save & Close'}</button>
			</div>
		</footer>
	</div>
</div>

<style>
	.metadata-row { display: grid; grid-template-columns: 8rem minmax(0, 1fr); gap: 0.75rem; }
	.metadata-controls { display: flex; flex-direction: column; gap: 0.5rem; }
	@media (min-width: 640px) {
		.metadata-controls { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; }
		.metadata-options { max-width: 12rem; padding-top: 0.5rem; }
		.metadata-controls > p { grid-column: 1 / -1; }
	}
	@media (max-width: 639px) { .metadata-row { grid-template-columns: minmax(0, 1fr); gap: 0.375rem; } }
	.secondary { border: 1px solid var(--color-surface-border); background: var(--color-surface-700); color: var(--color-surface-text); transition: background-color 150ms ease; }
	.secondary:hover:not(:disabled) { background: var(--color-surface-600); }
	.secondary:focus-visible, .value-input:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	.secondary:disabled { opacity: 0.5; cursor: not-allowed; }
	.value-input { border: 1px solid var(--color-surface-border); background: var(--color-surface-700); color: var(--color-surface-text); }
	.rating-star { color: var(--color-surface-text-muted); }
	.rating-star.filled { color: #facc15; }
</style>
