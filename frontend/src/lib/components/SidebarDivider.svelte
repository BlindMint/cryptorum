<script lang="ts">
	import { onMount, tick } from 'svelte';
	import type { SidebarDivider } from '$lib/utils/sidebar-dividers';
	let { divider, first, last, startEditing = false, onrename, onmove, onremove, dragging = false }: {
		divider: SidebarDivider; first: boolean; last: boolean; startEditing?: boolean;
		dragging?: boolean;
		onrename: (label: string) => void; onmove: (direction: -1 | 1) => void; onremove: () => void;
	} = $props();
	let editing = $state(false);
	let label = $state('');
	let input = $state<HTMLInputElement>();
	let menu = $state<HTMLDetailsElement>();
	async function rename() {
		if (menu) menu.open = false;
		label = divider.label;
		editing = true;
		await tick();
		input?.focus();
		input?.select();
	}
	async function save(e: SubmitEvent) {
		e.preventDefault();
		onrename(label.trim());
		editing = false;
		await tick();
		menu?.querySelector('summary')?.focus();
	}
	onMount(() => { if (startEditing) void rename(); });
</script>

<svelte:window onkeydown={(e) => { if (e.key === 'Escape' && menu?.open) { menu.open = false; menu.querySelector('summary')?.focus(); } }} onpointerdown={(e) => { if (menu && !e.composedPath().includes(menu)) menu.open = false; }} />
<div class="sidebar-divider relative mx-2.5 my-2" class:dragging class:compact={!divider.label && !editing} data-divider-id={divider.id}
	role="listitem" class:can-drag={!editing}>
	{#if editing}
		<form onsubmit={save} class="flex gap-1">
			<input bind:this={input} bind:value={label} aria-label="Divider label" placeholder="Label (optional)" maxlength="80"
				class="min-w-0 flex-1 rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-1 text-xs text-[var(--color-surface-text)] focus:outline-2 focus:outline-[var(--color-primary-500)]"
				onkeydown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); editing = false; } }} />
			<button type="submit" class="accent-action rounded px-2 py-1 text-xs">Save</button>
		</form>
	{:else}
		<div class="divider-row flex min-h-6 items-center gap-2">
			<span class="h-px min-w-2 flex-1 bg-[var(--color-surface-border)]/80" aria-hidden="true"></span>
			{#if divider.label}
				<span class="max-w-[72%] truncate text-[10.5px] font-semibold uppercase tracking-[0.08em] text-[var(--color-surface-text-muted)]" title={divider.label}>
					{divider.label}
				</span>
				<span class="h-px min-w-2 flex-1 bg-[var(--color-surface-border)]/80" aria-hidden="true"></span>
			{/if}
			<details bind:this={menu}>
				<summary
					class="divider-actions flex h-6 w-6 cursor-pointer list-none items-center justify-center rounded-md text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] focus-visible:outline-2 focus-visible:outline-[var(--color-primary-500)]"
					aria-label="Actions for {divider.label || 'divider'}"
					title="Divider actions"
				>
					<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
						<circle cx="5" cy="12" r="2" />
						<circle cx="12" cy="12" r="2" />
						<circle cx="19" cy="12" r="2" />
					</svg>
				</summary>
				<div class="floating-surface absolute right-0 top-full z-[85] mt-1 w-36 rounded-md border border-[var(--color-surface-border)] p-1 text-xs text-[var(--color-surface-text)] shadow-lg">
					<button type="button" onclick={rename}>Rename</button>
					<button type="button" disabled={first} onclick={() => { if (menu) menu.open = false; onmove(-1); menu?.querySelector('summary')?.focus(); }}>Move up</button>
					<button type="button" disabled={last} onclick={() => { if (menu) menu.open = false; onmove(1); menu?.querySelector('summary')?.focus(); }}>Move down</button>
					<div class="my-1 border-t border-[var(--color-surface-border)]/70"></div>
					<button type="button" class="divider-remove-btn" onclick={onremove}>Remove divider</button>
				</div>
			</details>
		</div>
	{/if}
</div>

<style>
	.compact { margin-top: 2px; margin-bottom: 2px; }
	.compact .divider-row { height: 14px; min-height: 14px; }
	.compact details { position: absolute; right: 0; top: 50%; transform: translateY(-50%); }
	.compact .divider-actions { background: var(--color-surface-overlay); }
	.can-drag { cursor: grab; user-select: none; }
	.dragging { opacity: 0.5; cursor: grabbing; }
	summary::-webkit-details-marker { display: none; }
	details button { display: block; width: 100%; padding: 6px 8px; border-radius: 4px; text-align: left; transition: background-color 140ms ease, color 140ms ease; }
	details button:hover:not(:disabled) { background: var(--color-surface-base); }
	details button:disabled { opacity: 0.4; cursor: default; }
	.divider-remove-btn { color: #f87171; }
	.divider-remove-btn:hover:not(:disabled) { background: rgb(239 68 68 / 0.14); color: #fca5a5; }
	@media (hover: hover) {
		.divider-actions { opacity: 0; }
		.sidebar-divider:hover .divider-actions, .sidebar-divider:focus-within .divider-actions { opacity: 1; }
	}
</style>
