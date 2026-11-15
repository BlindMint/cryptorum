<script lang="ts">
	import FolderTree from './FolderTree.svelte';
	import { untrack } from 'svelte';
	import { folderHref, type FolderRoot, type FolderEntry, type FolderPage } from '$lib/utils/folders';
	let { root, path = '', name, activeRoot, activePath = '', onnavigate, view = 'list' }: {
		root: FolderRoot; path?: string; name: string; activeRoot?: string; activePath?: string;
		onnavigate?: () => void; view?: string;
	} = $props();
	let expanded = $state(false);
	let loading = $state(false);
	let loaded = $state(false);
	let children = $state<FolderEntry[]>([]);
	let hasMore = $state(false);
	let error = $state('');
	let controller: AbortController | undefined;
	const active = $derived(activeRoot === root.id && activePath === path);
	async function load(more = false) {
		if (loading) return;
		loading = true; error = ''; controller?.abort(); controller = new AbortController();
		try {
			const query = new URLSearchParams({ root: root.id, path, directories: '1', limit: '200', offset: more ? String(children.length) : '0' });
			const response = await fetch(`/api/folders/entries?${query}`, { signal: controller.signal });
			if (!response.ok) throw new Error('Could not load subfolders.');
			const data: FolderPage = await response.json();
			children = more ? [...children, ...data.entries] : data.entries;
			hasMore = data.has_more; loaded = true;
		} catch (reason) { if (!(reason instanceof DOMException && reason.name === 'AbortError')) error = 'Could not load subfolders.'; }
		finally { loading = false; }
	}
	$effect(() => {
		if (activeRoot === root.id && (activePath === path || activePath.startsWith(path ? `${path}/` : ''))) {
			expanded = true;
			untrack(() => { if (!loaded && !loading && !error) void load(); });
		}
	});
	$effect(() => () => controller?.abort());
	function toggle() { expanded = !expanded; if (expanded && !loaded) void load(); }
	function navigate(event: MouseEvent) {
		if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
		if (root.available) {
			if (active) {
				event.preventDefault();
				toggle();
			} else {
				expanded = true;
				if (!loaded) void load();
			}
		}
		onnavigate?.();
	}
</script>

<li class="min-w-0">
	<div class="flex min-w-0 items-center rounded-md" class:active>
		<button type="button" onclick={toggle} disabled={!root.available} aria-expanded={expanded} aria-label={`${expanded ? 'Collapse' : 'Expand'} ${name}`} class="tree-toggle shrink-0 rounded p-1.5 text-xs focus-visible:outline-2">{expanded ? '▾' : '▸'}</button>
		<a href={folderHref(root.id, path, view)} onclick={navigate} aria-current={active ? 'page' : undefined} class="min-w-0 flex-1 truncate rounded px-1 py-1.5 text-sm focus-visible:outline-2" title={name}>{name}{!root.available ? ' · Offline' : ''}</a>
	</div>
	{#if expanded}
		<ul class="ml-3 min-w-0 border-l border-[var(--color-surface-border)] pl-1">
			{#each children as child (child.path)}<FolderTree {root} path={child.path} name={child.name} {activeRoot} {activePath} {onnavigate} {view} />{/each}
			{#if loading}<li class="px-2 py-1 text-xs text-[var(--color-surface-text-muted)]">Loading…</li>{/if}
			{#if error}<li><button type="button" class="px-2 py-1 text-xs text-[var(--color-primary-400)]" onclick={() => load()}>Retry loading subfolders</button></li>{/if}
			{#if hasMore}<li><button type="button" class="px-2 py-1 text-xs text-[var(--color-primary-400)]" onclick={() => load(true)}>More folders…</button></li>{/if}
		</ul>
	{/if}
</li>

<style>
	a, .tree-toggle { color: var(--color-surface-text); }
	a:hover, .tree-toggle:hover:not(:disabled) { background: var(--color-surface-700); }
	.active { background: color-mix(in srgb, var(--color-primary-500) 15%, transparent); }
	.active a { color: var(--color-primary-400); }
	.tree-toggle:disabled { opacity: 0.4; }
</style>
