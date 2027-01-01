<script lang="ts">
	import { onMount, onDestroy, tick, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/stores';
	import FolderTree from '$lib/components/FolderTree.svelte';
	import BookCoverFrame from '$lib/components/BookCoverFrame.svelte';
	import BookCoverProgressChip from '$lib/components/BookCoverProgressChip.svelte';
	import BulkMetadataEditModal from '$lib/components/BulkMetadataEditModal.svelte';
	import LibraryModal from '$lib/components/LibraryModal.svelte';
	import ThemedSelect from '$lib/components/ThemedSelect.svelte';
	import { appActivity, getFormatColor } from '$lib/stores';
	import { getBookReaderHref, getReaderRouteKind } from '$lib/utils/book-formats';
	import { formatProgressLabel } from '$lib/utils/cover-progress';
	import { getInlineMetadataEditUrl, startMetadataEditSession } from '$lib/utils/metadata-edit-session';
	import { folderHref, parentFolder, folderEntryKey, selectedBookIds, coveringLibraries, formatFolderSize, type FolderRoot, type FolderLibrary, type FolderEntry, type FolderPage } from '$lib/utils/folders';

	let roots = $state<FolderRoot[]>([]);
	let libraries = $state<FolderLibrary[]>([]);
	let ready = $state(false);
	let loading = $state(false);
	let entries = $state<FolderEntry[]>([]);
	let total = $state(0);
	let hasMore = $state(false);
	let truncated = $state(false);
	let unreadable = $state(0);
	let error = $state('');
	let message = $state('');
	let drawer = $state(false);
	let filterText = $state('');
	let searchElement: HTMLInputElement;
	let selected = $state<Map<string, FolderEntry>>(new Map());
	let allSelection = $state<{ book_ids: number[]; file_count: number; book_count: number } | null>(null);
	let selecting = $state(false);
	let bulkIds = $state<number[] | null>(null);
	let addLibrary = $state(false);
	let libraryChoice = $state('');
	let indexing = $state(false);
	let lastJob = $state<{ id: number; status: string; completed_items: number; failed_items: number; total_items: number } | null>(null);
	let controller: AbortController | undefined;
	let rootController: AbortController | undefined;
	let selectionController: AbortController | undefined;
	let filterTimer: ReturnType<typeof setTimeout> | undefined;
	let jobTimer: ReturnType<typeof setTimeout> | undefined;
	let disposed = false;
	let requestVersion = 0;
	const rootId = $derived($page.url.searchParams.get('root') || '');
	const currentPath = $derived($page.url.searchParams.get('path') || '');
	const query = $derived($page.url.searchParams.get('q') || '');
	const scope = $derived($page.url.searchParams.get('scope') === 'all' ? 'all' : 'folder');
	const recursive = $derived($page.url.searchParams.get('recursive') === '1');
	const view = $derived($page.url.searchParams.get('view') === 'grid' ? 'grid' : 'list');
	const sort = $derived($page.url.searchParams.get('sort') || 'name');
	const direction = $derived($page.url.searchParams.get('direction') === 'desc' ? 'desc' : 'asc');
	const activeRoot = $derived(roots.find(root => root.id === rootId));
	const here = $derived(`${$page.url.pathname}${$page.url.search}`);
	const dataKey = $derived(JSON.stringify({ rootId, currentPath, query, scope, recursive, sort, direction }));
	const selectedEntries = $derived([...selected.values()]);
	const bookIds = $derived(allSelection?.book_ids ?? selectedBookIds(selectedEntries));
	const selectionCount = $derived(allSelection?.file_count ?? selected.size);
	const pendingFiles = $derived(selectedEntries.filter(entry => !entry.catalog && entry.supported && !entry.unavailable));
	const absoluteFolder = $derived(activeRoot ? `${activeRoot.path.replace(/\/+$/, '')}${currentPath ? `/${currentPath}` : ''}` : '');
	const candidates = $derived(coveringLibraries(libraries, pendingFiles.length ? pendingFiles.map(entry => {
		const root = roots.find(root => root.id === entry.root_id)!; return `${root.path.replace(/\/+$/, '')}/${entry.path}`;
	}) : absoluteFolder ? [absoluteFolder] : []));
	const libraryId = $derived(candidates.some(library => String(library.id) === libraryChoice) ? libraryChoice : String(candidates[0]?.id ?? ''));
	const breadcrumbs = $derived(currentPath.split('/').filter(Boolean).map((name, index, parts) => ({ name, path: parts.slice(0, index + 1).join('/') })));
	const selectableVisible = $derived(entries.filter(entry => entry.kind === 'file' && !entry.unavailable && (entry.catalog || entry.supported)));

	async function readError(response: Response) {
		const data = await response.json().catch(() => ({})); return data.error || 'The request failed. Try again.';
	}
	function params() {
		const params = new URLSearchParams({ root: rootId, path: currentPath, q: query, scope, sort, direction, limit: '100' });
		if (recursive) params.set('recursive', '1');
		return params;
	}
	async function loadRoots() {
		error = ''; rootController?.abort(); rootController = new AbortController();
		try {
			const response = await fetch('/api/folders/roots', { signal: rootController.signal, cache: 'no-store' });
			if (!response.ok) throw new Error(await readError(response));
			const data = await response.json(); if (disposed) return;
			roots = data.roots || []; libraries = data.libraries || []; ready = true;
		} catch (reason) { if (!disposed && !(reason instanceof DOMException && reason.name === 'AbortError')) error = reason instanceof Error ? reason.message : 'Could not load folders.'; }
	}
	function clearSelection() { selected = new Map(); allSelection = null; selectionController?.abort(); selecting = false; }
	async function load(more = false, clear = false) {
		const version = ++requestVersion;
		controller?.abort();
		if (clear) clearSelection();
		if (!ready || (!rootId && scope !== 'all')) { entries = []; total = 0; hasMore = false; loading = false; return; }
		controller = new AbortController();
		loading = true; error = '';
		const queryParams = params(); queryParams.set('offset', more ? String(entries.length) : '0');
		try {
			const response = await fetch(`/api/folders/entries?${queryParams}`, { signal: controller.signal, cache: 'no-store' });
			if (!response.ok) throw new Error(await readError(response));
			const data: FolderPage = await response.json();
			if (disposed || version !== requestVersion) return;
			entries = more ? [...entries, ...data.entries] : data.entries;
			total = data.total; hasMore = data.has_more; truncated = data.truncated; unreadable = data.unreadable;
		} catch (reason) {
			if (!disposed && version === requestVersion && !(reason instanceof DOMException && reason.name === 'AbortError')) { entries = []; total = 0; hasMore = false; error = reason instanceof Error ? reason.message : 'Could not read folder.'; }
		} finally { if (version === requestVersion) loading = false; }
	}
	onMount(() => { void loadRoots(); });
	onDestroy(() => { disposed = true; requestVersion++; controller?.abort(); rootController?.abort(); selectionController?.abort(); clearTimeout(filterTimer); clearTimeout(jobTimer); });
	$effect(() => { const key = dataKey; const loaded = ready; untrack(() => { if (loaded) { filterText = query; void load(false, true); } }); });
	function updateUrl(changes: Record<string, string | null>, replace = false) {
		const next = new URL($page.url);
		for (const [key, value] of Object.entries(changes)) { if (value) next.searchParams.set(key, value); else next.searchParams.delete(key); }
		void goto(`${next.pathname}${next.search}`, { replaceState: replace, keepFocus: true, noScroll: true });
	}
	function filter(value: string) {
		filterText = value; clearTimeout(filterTimer);
		filterTimer = setTimeout(() => updateUrl({ q: value.trim() || null, ...(!activeRoot ? { scope: 'all' } : {}) }, true), 250);
	}
	function switchScope(next: 'folder' | 'all') { clearTimeout(filterTimer); updateUrl({ scope: next === 'all' ? 'all' : null, q: filterText.trim() || null }); void tick().then(() => searchElement?.focus()); }
	function canOpen(entry: FolderEntry) { return !entry.unavailable && !!entry.catalog && !!getReaderRouteKind(entry.format); }
	function reader(entry: FolderEntry) { return getBookReaderHref(entry.catalog!.book_id, entry.format, here, entry.catalog!.file_id); }
	function isSelected(entry: FolderEntry) { return allSelection ? !!entry.catalog && !entry.unavailable : selected.has(folderEntryKey(entry)); }
	function toggle(entry: FolderEntry) {
		if (allSelection) return;
		const next = new Map(selected), key = folderEntryKey(entry); if (next.has(key)) next.delete(key); else next.set(key, entry); selected = next;
	}
	function selectVisible() {
		allSelection = null; const next = new Map(selected);
		const remove = selectableVisible.every(entry => next.has(folderEntryKey(entry)));
		for (const entry of selectableVisible) { if (remove) next.delete(folderEntryKey(entry)); else next.set(folderEntryKey(entry), entry); }
		selected = next;
	}
	async function selectAllIndexed() {
		const key = dataKey; selecting = true; error = '';
		selectionController?.abort(); selectionController = new AbortController();
		try {
			const response = await fetch(`/api/folders/selection?${params()}`, { signal: selectionController.signal, cache: 'no-store' });
			if (!response.ok) throw new Error(await readError(response));
			const data = await response.json(); if (disposed || key !== dataKey) return;
			selected = new Map(); allSelection = data;
		} catch (reason) { if (!disposed && key === dataKey && !(reason instanceof DOMException && reason.name === 'AbortError')) error = reason instanceof Error ? reason.message : 'Could not select files.'; }
		finally { if (key === dataKey) selecting = false; }
	}
	function edit(ids: number[]) {
		if (!ids.length) return;
		const session = startMetadataEditSession(ids, here);
		void goto(getInlineMetadataEditUrl(ids[0], session, 0));
	}
	async function watchJob(id: number) {
		clearTimeout(jobTimer);
		try {
			const response = await fetch(`/api/jobs/${id}?summary=1`, { cache: 'no-store' });
			if (!response.ok) throw new Error();
			const job = await response.json(); if (disposed || lastJob?.id !== id) return; lastJob = job;
			if (['completed', 'failed', 'cancelled', 'interrupted'].includes(job.status)) { await loadRoots(); await load(false, true); return; }
		} catch { if (disposed || lastJob?.id !== id) return; }
		if (!disposed && lastJob?.id === id) jobTimer = setTimeout(() => void watchJob(id), 2000);
	}
	function queued(job: any) { lastJob = job; void appActivity.refresh(); void watchJob(job.id); }
	async function indexSelection() {
		if (!libraryId || indexing) return;
		indexing = true; error = ''; message = '';
		try {
			const body = pendingFiles.length ? { library_id: Number(libraryId), files: pendingFiles.map(entry => ({ root: entry.root_id, path: entry.path })) } : { library_id: Number(libraryId), root: rootId, path: currentPath };
			const response = await fetch('/api/folders/index', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
			if (!response.ok) throw new Error(await readError(response));
			queued(await response.json()); message = pendingFiles.length ? 'Selected files queued for indexing.' : 'Folder and subfolders queued for indexing.';
		} catch (reason) { error = reason instanceof Error ? reason.message : 'Could not queue indexing.'; }
		finally { indexing = false; }
	}
	function status(entry: FolderEntry) {
		if (entry.unavailable) return 'Unavailable';
		if (!entry.catalog) return entry.supported ? 'Not indexed' : 'Unsupported';
		return ({ reading: 'Reading', finished: 'Finished', unread: 'Unread' } as Record<string, string>)[entry.catalog.status] || 'Unread';
	}
</script>

<svelte:head><title>Folders · Cryptorum</title></svelte:head>
<div class="folders-page flex h-full min-h-0 flex-col gap-4 p-3 sm:p-5">
	<header class="flex flex-wrap items-center justify-between gap-3">
		<div><h1 class="text-2xl font-bold text-[var(--color-surface-text)]">Folders</h1><p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">Browse files by their directory structure.</p></div>
		<div class="flex flex-wrap gap-2"><button type="button" class="secondary rounded-lg px-3 py-2 text-sm lg:hidden" onclick={() => drawer = true}>Browse folders</button><button type="button" class="secondary rounded-lg px-3 py-2 text-sm" disabled={loading} onclick={() => { void loadRoots(); void load(false, true); }}>Refresh</button></div>
	</header>
	<div class="folder-layout min-h-0 flex-1">
		{#if drawer}<button type="button" aria-label="Close folder navigation" onclick={() => drawer = false} class="fixed inset-0 z-[80] bg-black/60 lg:hidden"></button>{/if}
		<aside class:drawer class="folder-navigation min-h-0 overflow-auto rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-2" aria-label="Content roots and folders">
			<div class="mb-2 flex items-center justify-between px-2 py-1"><a href="/folders" onclick={() => drawer = false} class="text-sm font-semibold text-[var(--color-surface-text)]">Content roots</a><button type="button" class="secondary rounded px-2 py-1 lg:hidden" aria-label="Close folder navigation" onclick={() => drawer = false}>✕</button></div>
			<ul class="space-y-1">{#each roots as root (root.id)}<FolderTree {root} name={root.name} activeRoot={rootId} activePath={currentPath} {view} onnavigate={() => drawer = false} />{/each}</ul>
			<p class="mt-4 px-2 text-xs text-[var(--color-surface-text-muted)]">Only approved content roots are browsable.</p>
		</aside>
		<main class="flex min-h-0 min-w-0 flex-col gap-3">
			<nav aria-label="Folder location" class="flex flex-wrap items-center gap-2 break-all text-sm text-[var(--color-surface-text)]">
				<a href="/folders" class="text-[var(--color-primary-400)] hover:underline">Folders</a>
				{#if activeRoot}<span aria-hidden="true">/</span><a href={folderHref(rootId, '', view)} class="text-[var(--color-primary-400)] hover:underline">{activeRoot.name}</a>{#each breadcrumbs as part}<span aria-hidden="true">/</span><a href={folderHref(rootId, part.path, view)} class="hover:underline">{part.name}</a>{/each}{/if}
				{#if scope === 'all'}<span class="text-[var(--color-surface-text-muted)]">· Find anywhere</span>{/if}
			</nav>
			<div class="flex flex-wrap items-center gap-2">
				{#if activeRoot && scope === 'folder'}<a href={currentPath ? folderHref(rootId, parentFolder(currentPath), view) : '/folders'} class="secondary rounded-lg px-3 py-2 text-sm" aria-label="Parent folder">↑ Up</a>{/if}
				<label class="min-w-40 flex-1"><span class="sr-only">{scope === 'all' || !activeRoot ? 'Find indexed files across roots' : 'Filter this folder'}</span><input bind:this={searchElement} value={filterText} oninput={(event) => filter(event.currentTarget.value)} placeholder={scope === 'all' || !activeRoot ? 'Find indexed files by filename, path or title…' : 'Filter this folder…'} class="value-input w-full rounded-lg px-3 py-2 text-sm" /></label>
				{#if activeRoot}<button type="button" class:accent-action={scope === 'folder'} class:secondary={scope !== 'folder'} class="rounded-lg px-3 py-2 text-xs" aria-pressed={scope === 'folder'} onclick={() => switchScope('folder')}>This folder</button>{/if}
				<button type="button" class:accent-action={scope === 'all'} class:secondary={scope !== 'all'} class="rounded-lg px-3 py-2 text-xs" aria-pressed={scope === 'all'} onclick={() => switchScope('all')}>Find anywhere</button>
			</div>
			{#if activeRoot || scope === 'all'}
				<div class="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--color-surface-text-muted)]">
					<div class="flex flex-wrap items-center gap-3">{#if scope === 'folder'}<label class="inline-flex items-center gap-2"><input type="checkbox" checked={recursive} onchange={(event) => updateUrl({ recursive: event.currentTarget.checked ? '1' : null })} />Include subfolders</label>{/if}<span>{total} entries{loading ? ' · Loading…' : ''}</span></div>
					<div class="flex flex-wrap items-center gap-2"><ThemedSelect id="folder-sort" label="Sort files" value={sort} options={[{ value: 'name', label: 'Filename' }, { value: 'modified', label: 'Modified' }, { value: 'size', label: 'Size' }]} onchange={(value) => updateUrl({ sort: value === 'name' ? null : value })} />
						<button type="button" class="secondary rounded px-2 py-1.5" aria-label="Toggle sort direction" onclick={() => updateUrl({ direction: direction === 'asc' ? 'desc' : null })}>{direction === 'asc' ? '↑' : '↓'}</button>
						<button type="button" class:accent-action={view === 'list'} class:secondary={view !== 'list'} class="rounded px-2 py-1.5" aria-pressed={view === 'list'} onclick={() => updateUrl({ view: null })}>List</button><button type="button" class:accent-action={view === 'grid'} class:secondary={view !== 'grid'} class="rounded px-2 py-1.5" aria-pressed={view === 'grid'} onclick={() => updateUrl({ view: 'grid' })}>Covers</button>
					</div>
				</div>
			{/if}
			{#if scope === 'all'}<p class="text-xs text-[var(--color-surface-text-muted)]">The finder searches indexed files across approved roots. Open a folder to see unindexed files and empty directories.</p>{/if}
			{#if error}<div role="alert" class="rounded-lg border border-red-400/40 p-3 text-sm text-[var(--color-surface-text)]">{error} <button type="button" class="ml-2 underline" onclick={() => ready ? load() : loadRoots()}>Retry</button></div>{/if}
			{#if truncated || unreadable}<p class="rounded-lg border border-[var(--color-surface-border)] p-3 text-xs text-[var(--color-surface-text-muted)]">{truncated ? 'This folder is too large to list completely. Choose a narrower folder.' : ''} {unreadable ? `${unreadable} entries could not be read.` : ''}</p>{/if}
			<div class="min-h-0 flex-1 overflow-auto rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
				{#if !rootId && scope !== 'all'}
					{#if !ready}<p class="p-5 text-sm text-[var(--color-surface-text-muted)]">Loading content roots…</p>{/if}
					<div class="grid gap-3 p-4 sm:grid-cols-2">{#each roots as root}<a href={folderHref(root.id, '', view)} class="secondary min-w-0 rounded-lg p-4"><div class="text-lg" aria-hidden="true">▰</div><h2 class="mt-2 font-semibold">{root.name}</h2><p class="mt-1 break-all text-xs text-[var(--color-surface-text-muted)]">{root.path}</p>{#if !root.available}<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Offline or unavailable</p>{/if}</a>{/each}</div>
					{#if ready && roots.length === 0}<p class="p-5 text-sm text-[var(--color-surface-text-muted)]">Configure a content root in folders.roots to start browsing.</p>{/if}
				{:else if entries.length === 0}<p class="p-6 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading files…' : scope === 'all' && !query ? 'Search for an indexed filename, folder path, or book title.' : query ? 'No matching entries.' : 'This folder is empty.'}</p>
				{:else if view === 'list'}
					<table class="w-full text-left text-sm"><thead class="sticky top-0 z-10 bg-[var(--color-surface-base)] text-xs text-[var(--color-surface-text-muted)]"><tr><th class="w-10 p-3"><input type="checkbox" aria-label="Select visible files" disabled={!!allSelection || !selectableVisible.length} checked={!!selectableVisible.length && (allSelection ? true : selectableVisible.every(entry => isSelected(entry)))} onchange={selectVisible} /></th><th class="p-3">Filename</th><th class="hidden p-3 md:table-cell">Metadata title / Library</th><th class="hidden p-3 sm:table-cell">Size / Modified</th><th class="p-3">Status / Actions</th></tr></thead>
						<tbody>{#each entries as entry (folderEntryKey(entry))}<tr class="border-t border-[var(--color-surface-border)]" data-path={entry.path}>
							<td class="p-3 align-top">{#if entry.kind === 'file'}<input type="checkbox" aria-label={`Select ${entry.name}`} disabled={!!allSelection || entry.unavailable || (!entry.catalog && !entry.supported)} checked={isSelected(entry)} onchange={() => toggle(entry)} />{/if}</td>
							<td class="max-w-64 p-3 align-top"><div class="flex items-start gap-2"><span aria-hidden="true" class="text-[var(--color-primary-400)]">{entry.kind === 'directory' ? '▰' : '▱'}</span><div class="min-w-0">
								{#if entry.kind === 'directory'}<a href={folderHref(entry.root_id, entry.path, view)} class="break-all font-medium text-[var(--color-primary-400)] hover:underline">{entry.name}/</a>{:else if canOpen(entry)}<a href={reader(entry)} class="break-all font-medium text-[var(--color-surface-text)] hover:underline">{entry.name}</a>{:else}<span class="break-all text-[var(--color-surface-text-muted)]">{entry.name}</span>{/if}
								{#if scope === 'all' || recursive}<p class="mt-1 break-all text-[10px] text-[var(--color-surface-text-muted)]">{entry.root_name} / {parentFolder(entry.path) || '/'}</p>{/if}
								{#if entry.link}<span class="text-[10px] text-[var(--color-surface-text-muted)]">Linked location</span>{/if}
							</div></div></td>
							<td class="hidden max-w-48 p-3 align-top md:table-cell"><p class="break-words text-[var(--color-surface-text)]">{entry.catalog?.title || '—'}</p>{#if entry.catalog}<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">{entry.catalog.library_name}</p>{/if}</td>
							<td class="hidden whitespace-nowrap p-3 align-top text-xs text-[var(--color-surface-text-muted)] sm:table-cell">{entry.kind === 'file' && !entry.unavailable ? formatFolderSize(entry.size) : '—'}<p class="mt-1">{entry.modified_at ? new Date(entry.modified_at * 1000).toLocaleDateString() : ''}</p></td>
							<td class="p-3 align-top"><div class="flex flex-wrap items-center gap-2">{#if entry.kind === 'file'}<span class="text-xs tabular-nums text-[var(--color-surface-text-muted)]">{status(entry)}{entry.catalog?.status === 'reading' ? ` · ${formatProgressLabel(entry.catalog.percent)}` : ''}</span>{/if}
								{#if canOpen(entry)}<a href={reader(entry)} class="accent-action rounded px-2 py-1 text-xs" aria-label={`Open ${entry.name}`}>Open</a>{/if}
								{#if entry.catalog && !entry.unavailable}<button type="button" class="secondary rounded px-2 py-1 text-xs" aria-label={`Edit metadata for ${entry.name}`} onclick={() => edit([entry.catalog!.book_id])}>Edit</button>{/if}
								{#if scope === 'all' || recursive}<a href={folderHref(entry.root_id, parentFolder(entry.path), view)} class="text-xs text-[var(--color-primary-400)] hover:underline" aria-label={`Reveal folder for ${entry.name}`}>Reveal folder</a>{/if}
							</div></td>
						</tr>{/each}</tbody>
					</table>
				{:else}
					<div class="file-grid grid grid-cols-2 gap-4 p-4 xl:grid-cols-4">{#each entries as entry (folderEntryKey(entry))}<article class="min-w-0" data-path={entry.path}>
						<div class="relative mb-2 overflow-hidden rounded-lg">
							{#if entry.kind === 'directory'}<a href={folderHref(entry.root_id, entry.path, view)} class="flex aspect-[2/3] items-center justify-center rounded-lg bg-[var(--color-surface-700)] text-[var(--color-primary-400)]" aria-label={`Open folder ${entry.name}`}><svg class="w-16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M3 7V5a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z" /></svg></a>
							{:else}<BookCoverFrame src={entry.catalog?.cover_path ? `/api/covers/${entry.catalog.book_id}/thumb` : null} alt={entry.name} format={entry.format} mode="cover" frameClass="aspect-[2/3]" placeholderSize="md" />
								<input type="checkbox" class="absolute left-2 top-2 z-20 h-5 w-5" aria-label={`Select ${entry.name}`} disabled={!!allSelection || entry.unavailable || (!entry.catalog && !entry.supported)} checked={isSelected(entry)} onchange={() => toggle(entry)} />
								{#if entry.format}{@const color = getFormatColor(entry.format)}<span class="cover-badge-outline cover-format-badge absolute right-2 top-2 px-1.5 py-0.5 text-[10px] uppercase" style:background-color={color.bg} style:color={color.text}>{entry.format}</span>{/if}
								{#if entry.catalog && (entry.catalog.percent > 0 || entry.catalog.status === 'reading')}<BookCoverProgressChip href={canOpen(entry) ? reader(entry) : '#'} disabled={!canOpen(entry)} percent={entry.catalog.percent} title={entry.catalog.title} format={entry.format} />{/if}
							{/if}
						</div>
						{#if entry.kind === 'directory' || canOpen(entry)}<a href={entry.kind === 'directory' ? folderHref(entry.root_id, entry.path, view) : reader(entry)} class="block break-all text-sm font-medium text-[var(--color-surface-text)] hover:underline">{entry.name}</a>{:else}<span class="block break-all text-sm font-medium text-[var(--color-surface-text-muted)]">{entry.name}</span>{/if}
						{#if entry.kind === 'file'}<p class="mt-1 truncate text-xs text-[var(--color-surface-text-muted)]">{entry.catalog?.title || status(entry)}</p><div class="mt-2 flex flex-wrap gap-2">{#if canOpen(entry)}<a href={reader(entry)} class="accent-action rounded px-2 py-1 text-xs">Open</a>{/if}{#if entry.catalog && !entry.unavailable}<button type="button" class="secondary rounded px-2 py-1 text-xs" onclick={() => edit([entry.catalog!.book_id])}>Edit metadata</button>{/if}<a href={folderHref(entry.root_id, parentFolder(entry.path), view)} class="text-xs text-[var(--color-primary-400)]">Reveal</a></div>{/if}
					</article>{/each}</div>
				{/if}
				{#if hasMore}<div class="p-4 text-center"><button type="button" class="secondary rounded-lg px-4 py-2 text-sm" disabled={loading} onclick={() => load(true)}>{loading ? 'Loading…' : `Load more (${entries.length} of ${total})`}</button></div>{/if}
			</div>
			{#if activeRoot || scope === 'all'}
				<div class="flex flex-wrap items-center gap-2 text-xs"><button type="button" class="secondary rounded px-3 py-2" disabled={loading || !selectableVisible.length} onclick={selectVisible}>Select visible files</button><button type="button" class="secondary rounded px-3 py-2" disabled={loading || selecting || !entries.some(entry => entry.catalog)} onclick={selectAllIndexed}>{selecting ? 'Selecting…' : 'Select all indexed files in this scope'}</button></div>
			{/if}
			{#if selectionCount > 0}<section aria-label="Selected files" class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-3"><p class="mb-2 text-sm text-[var(--color-surface-text)]">{selectionCount} files selected · {bookIds.length} books{pendingFiles.length ? ` · ${pendingFiles.length} not indexed` : ''}{allSelection ? ' · All indexed files in scope' : ''}</p>
				<div class="flex flex-wrap gap-2"><button type="button" class="accent-action rounded-lg px-3 py-2 text-xs" disabled={!bookIds.length} onclick={() => bulkIds = [...bookIds]}>Edit metadata in bulk ({bookIds.length} books)</button><button type="button" class="secondary rounded-lg px-3 py-2 text-xs" disabled={!bookIds.length} onclick={() => edit(bookIds)}>Edit one by one</button><button type="button" class="secondary rounded-lg px-3 py-2 text-xs" onclick={clearSelection}>Clear selection</button></div>
				{#if pendingFiles.length}<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Metadata actions apply to indexed books. Index the remaining files to edit their metadata.</p>{/if}
			</section>{/if}
			{#if activeRoot && scope === 'folder'}<div class="flex flex-wrap items-center gap-2">
				{#if candidates.length}<ThemedSelect id="folder-target-library" label="Index into library" value={libraryId} options={candidates.map(library => ({ value: String(library.id), label: library.name }))} onchange={(value) => libraryChoice = value} /><button type="button" class="secondary rounded-lg px-3 py-2 text-xs" disabled={indexing || !activeRoot.available} onclick={indexSelection}>{indexing ? 'Queuing…' : pendingFiles.length ? `Index ${pendingFiles.length} selected files` : 'Scan folder & subfolders'}</button>
				{:else}<button type="button" class="secondary rounded-lg px-3 py-2 text-xs" disabled={!activeRoot.available} onclick={() => addLibrary = true}>Add this folder as a library</button><span class="text-xs text-[var(--color-surface-text-muted)]">A library covering this location is needed for indexing.</span>{/if}
			</div>{/if}
			{#if message || lastJob}<p role="status" class="text-xs text-[var(--color-surface-text-muted)]">{message} {#if lastJob}<a href="/settings?tab=jobs&job_id={lastJob.id}" class="text-[var(--color-primary-400)] hover:underline">Job #{lastJob.id}: {lastJob.status} · {lastJob.completed_items + lastJob.failed_items} processed · {lastJob.failed_items} failed</a>{/if}</p>{/if}
		</main>
	</div>
</div>

{#if bulkIds}<BulkMetadataEditModal bookIds={bulkIds} selectionCount={bulkIds.length} onClose={() => bulkIds = null} onSaved={queued} />{/if}
{#if addLibrary && activeRoot}<LibraryModal open={true} library={{ name: '', paths: [absoluteFolder] }} onClose={() => addLibrary = false} onSaved={async () => { addLibrary = false; await loadRoots(); await load(false, true); await (window as any).refreshSidebar?.(); }} />{/if}

<style>
	.folder-layout { display: grid; grid-template-columns: 15rem minmax(0, 1fr); gap: 1rem; }
	.secondary { border: 1px solid var(--color-surface-border); background: var(--color-surface-base); color: var(--color-surface-text); }
	.secondary:hover:not(:disabled) { background: var(--color-surface-700); }
	.secondary:focus-visible, a:focus-visible, input:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	.secondary:disabled { opacity: 0.45; cursor: not-allowed; }
	.value-input { border: 1px solid var(--color-surface-border); background: var(--color-surface-base); color: var(--color-surface-text); }
	@media (max-width: 1023px) {
		.folder-layout { grid-template-columns: minmax(0, 1fr); }
		.folder-navigation { display: none; }
		.folder-navigation.drawer { display: block; position: fixed; inset: 0 auto 0 0; z-index: 90; width: min(85vw, 320px); border-radius: 0; }
	}
</style>
