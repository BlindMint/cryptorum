<script lang="ts" generics="T extends string">
	import { onMount, tick } from 'svelte';

	let { tabs, value, idPrefix, label = 'Reader settings tabs', onchange }: {
		tabs: readonly { id: T; label: string; iconPath?: string; iconOnly?: boolean }[];
		value: T;
		idPrefix: string;
		label?: string;
		onchange?: (value: T) => void;
	} = $props();
	let container = $state<HTMLDivElement>();
	let indicator = $state({ left: 0, width: 0 });

	function measure() {
		const active = container?.querySelector<HTMLButtonElement>('[aria-selected="true"]');
		if (!container || !active) return;
		const bounds = container.getBoundingClientRect();
		const selected = active.getBoundingClientRect();
		indicator = { left: selected.left - bounds.left + container.scrollLeft, width: selected.width };
	}

	$effect(() => { value; tabs; container; void tick().then(measure); });
	onMount(() => {
		const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
		if (container) {
			observer?.observe(container);
			container.querySelectorAll('button').forEach(button => observer?.observe(button));
		}
		window.addEventListener('resize', measure);
		void document.fonts?.ready.then(measure);
		measure();
		return () => { observer?.disconnect(); window.removeEventListener('resize', measure); };
	});

	async function handleKeydown(event: KeyboardEvent, index: number) {
		if (event.key === ' ' || event.key === 'Enter') { event.stopPropagation(); return; }
		let next = index;
		const rtl = container && getComputedStyle(container).direction === 'rtl';
		if (event.key === 'ArrowRight') next = (index + (rtl ? tabs.length - 1 : 1)) % tabs.length;
		else if (event.key === 'ArrowLeft') next = (index + (rtl ? 1 : tabs.length - 1)) % tabs.length;
		else if (event.key === 'Home') next = 0;
		else if (event.key === 'End') next = tabs.length - 1;
		else return;
		event.preventDefault();
		event.stopPropagation();
		onchange?.(tabs[next].id);
		await tick();
		container?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus();
	}
</script>

<div bind:this={container} class="reader-tabs" role="tablist" aria-label={label} onscroll={measure}>
	<span class="tab-indicator" aria-hidden="true" style:width={`${indicator.width}px`}
		style:transform={`translateX(${indicator.left}px)`} style:opacity={indicator.width > 0 ? 1 : 0}></span>
	{#each tabs as tab, index (tab.id)}
		<button type="button" id={`${idPrefix}-tab-${tab.id}`} role="tab" aria-selected={value === tab.id}
			aria-controls={`${idPrefix}-panel-${tab.id}`} aria-label={tab.label} title={tab.iconOnly ? tab.label : undefined} class:icon-only={tab.iconOnly} tabindex={value === tab.id ? 0 : -1}
			onclick={() => onchange?.(tab.id)} onkeydown={(event) => handleKeydown(event, index)}>
			{#if tab.iconPath}<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d={tab.iconPath}></path></svg>{/if}
			{#if !tab.iconOnly}{tab.label}{/if}
		</button>
	{/each}
</div>

<style>
	.reader-tabs { position: relative; display: flex; flex-shrink: 0; gap: 4px; overflow-x: auto; overflow-y: hidden; border-bottom: 1px solid var(--color-surface-border); }
	button { display: inline-flex; align-items: center; justify-content: center; gap: 6px; flex: 1; min-width: 0; min-height: 48px; padding: 12px 14px; border: 0; background: transparent; color: var(--color-surface-text-muted); font-size: 0.875rem; font-weight: 500; white-space: nowrap; cursor: pointer; transition: color 150ms ease-out; }
	.icon-only { padding: 12px; }
	.icon { width: 18px; height: 18px; flex-shrink: 0; }
	button:hover { color: var(--color-surface-text); }
	button[aria-selected='true'] { color: var(--color-primary-500); }
	button:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: -3px; }
	.tab-indicator { position: absolute; bottom: 0; left: 0; height: 2px; border-radius: 999px; background: var(--color-primary-500); pointer-events: none; transition: transform 160ms ease-out, width 160ms ease-out, opacity 120ms ease-out; }
	@media (prefers-reduced-motion: reduce) { button, .tab-indicator { transition: none; } }
</style>
