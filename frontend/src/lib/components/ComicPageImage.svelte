<script lang="ts">
	import { onMount, untrack } from 'svelte';
	let { src, page, enabled = true, observe = false, eager = false, ratio = 2 / 3,
		class: className = '', style = '', filter = '', onload, onstate }: {
		src: string; page: number; enabled?: boolean; observe?: boolean; eager?: boolean;
		ratio?: number; class?: string; style?: string; filter?: string;
		onload?: (event: Event) => void; onstate: (status: 'loading' | 'ready' | 'error') => void;
	} = $props();
	let surface = $state<HTMLDivElement>();
	let near = $state(false);
	let attempt = $state(0);
	let status = $state<'loading' | 'ready' | 'error'>('loading');
	let naturalWidth = $state(0);
	let naturalHeight = $state(0);
	const assigned = $derived(enabled && (!observe || near || eager));
	let previousSource = '';
	$effect(() => {
		const source = src;
		const active = assigned;
		attempt;
		untrack(() => {
			if (source !== previousSource) { previousSource = source; naturalWidth = 0; naturalHeight = 0; }
			if (active) { status = 'loading'; onstate('loading'); }
		});
	});
	// Retrying replaces this image request only; a failed neighbor never closes the reader.
	function retry() { status = 'loading'; onstate('loading'); attempt++; }
	onMount(() => {
		if (!observe || !surface) return;
		const root = surface.closest('.long-strip');
		const observer = new IntersectionObserver(entries => near = entries[0].isIntersecting,
			{ root, rootMargin: '150% 150%' });
		observer.observe(surface);
		return () => observer.disconnect();
	});
</script>
<div bind:this={surface} class="comic-image {className}" data-page={page} data-image-state={status}
	style={`aspect-ratio: ${ratio}; --natural-width: ${naturalWidth ? naturalWidth + 'px' : '100%'}; --natural-height: ${naturalHeight ? naturalHeight + 'px' : 'auto'}; ${style}`}>
	{#if assigned}
		{#key `${src}:${attempt}`}
			<img {src} alt="Page {page}" data-page={page} draggable="false" decoding="async" style:filter={filter}
				onload={async (event) => {
					const image = event.currentTarget as HTMLImageElement;
					naturalWidth = image.naturalWidth; naturalHeight = image.naturalHeight;
					const source = src;
					const version = attempt;
					onload?.(event);
					try {
						await image.decode();
						if (image.isConnected && src === source && attempt === version) { status = 'ready'; onstate('ready'); }
					} catch {
						if (image.isConnected && src === source && attempt === version) { status = 'error'; onstate('error'); }
					}
				}}
				onerror={() => { status = 'error'; onstate('error'); }} />
		{/key}
	{/if}
	{#if assigned && status === 'error'}
		<div class="image-status error" role="group" aria-label="Page {page} failed to load">
			<span>Page {page} could not be loaded.</span>
			<button type="button" class="accent-action" onclick={retry}>Retry page {page}</button>
		</div>
	{:else if assigned && status !== 'ready'}
		<div class="image-status" role="status">Loading page {page}…</div>
	{/if}
</div>
<style>
	.comic-image { position: relative; flex-shrink: 0; min-width: 0; }
	img { position: absolute; inset: 0; display: block; width: 100%; height: 100%; object-fit: contain; user-select: none; }
	.image-status { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; padding: 12px; color: var(--color-surface-text); font-size: 14px; text-align: center; }
	.error { background: var(--color-surface-base); }
	button { padding: 8px 12px; border-radius: 6px; cursor: pointer; }
</style>
