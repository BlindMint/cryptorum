<script lang="ts" generics="T extends string">
	import { onMount, tick } from 'svelte';

	let { id, label, value = $bindable(), options, disabled = false, onchange }: {
		id: string;
		label: string;
		value: T;
		options: readonly { value: T; label: string }[];
		disabled?: boolean;
		onchange?: (value: T) => void;
	} = $props();
	let root: HTMLDivElement;
	let trigger: HTMLButtonElement;
	let panel = $state<HTMLDivElement>();
	let open = $state(false);
	let left = $state(0);
	let top = $state(0);
	let width = $state(208);
	let height = $state(240);
	let search = '';
	let searchedAt = 0;
	const selectedLabel = $derived(options.find(option => option.value === value)?.label ?? value);

	function position() {
		if (!open || !panel || !trigger) return;
		const rect = trigger.getBoundingClientRect();
		for (let ancestor = trigger.parentElement; ancestor; ancestor = ancestor.parentElement) {
			if (!['auto', 'scroll', 'hidden'].includes(getComputedStyle(ancestor).overflowY)) continue;
			const clip = ancestor.getBoundingClientRect();
			if (rect.bottom < clip.top || rect.top > clip.bottom) { close(); return; }
		}
		const margin = 8;
		const below = Math.max(0, window.innerHeight - rect.bottom - margin - 4);
		const above = Math.max(0, rect.top - margin - 4);
		const down = below >= Math.min(panel.scrollHeight, 240) || below >= above;
		height = Math.min(240, down ? below : above);
		width = Math.min(Math.max(208, rect.width), window.innerWidth - margin * 2);
		left = Math.max(margin, Math.min(rect.right - width, window.innerWidth - width - margin));
		top = down ? rect.bottom + 4 : Math.max(margin, rect.top - Math.min(panel.scrollHeight, height) - 4);
	}
	function close(restoreFocus = false) {
		open = false;
		search = '';
		if (restoreFocus) trigger?.focus({ preventScroll: true });
	}
	async function show(index = options.findIndex(option => option.value === value)) {
		if (disabled) return;
		open = true;
		await tick();
		if (!open) return;
		position();
		panel?.querySelectorAll<HTMLButtonElement>('button')[Math.max(0, index)]?.focus({ preventScroll: true });
	}
	function choose(next: T) {
		value = next;
		onchange?.(next);
		close(true);
	}
	function keydown(event: KeyboardEvent) {
		if (!open) {
			if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
				event.preventDefault(); event.stopPropagation();
				void show(event.key === 'ArrowUp' ? options.length - 1 : undefined);
			}
			return;
		}
		if (event.key === 'Escape') {
			event.preventDefault(); event.stopPropagation(); close(true); return;
		}
		if (event.key === 'Tab') { close(true); return; }
		const buttons = [...(panel?.querySelectorAll<HTMLButtonElement>('button') ?? [])];
		if (!buttons.length) return;
		const current = buttons.indexOf(document.activeElement as HTMLButtonElement);
		let next = -1;
		if (event.key === 'ArrowDown') next = (current + 1) % buttons.length;
		else if (event.key === 'ArrowUp') next = (current - 1 + buttons.length) % buttons.length;
		else if (event.key === 'Home') next = 0;
		else if (event.key === 'End') next = buttons.length - 1;
		else if (event.key.length === 1 && event.key !== ' ' && !event.ctrlKey && !event.metaKey && !event.altKey) {
			const now = performance.now();
			search = now - searchedAt < 600 ? search + event.key.toLocaleLowerCase() : event.key.toLocaleLowerCase();
			searchedAt = now;
			for (let offset = 1; offset <= options.length; offset++) {
				const index = (current + offset + options.length) % options.length;
				if (options[index].label.toLocaleLowerCase().startsWith(search)) { next = index; break; }
			}
		}
		if (next >= 0) {
			event.preventDefault(); event.stopPropagation();
			buttons[next].focus({ preventScroll: true });
			buttons[next].scrollIntoView({ block: 'nearest' });
		}
	}
	onMount(() => {
		function outside(event: Event) {
			if (open && event.target instanceof Node && !root.contains(event.target)) close();
		}
		document.addEventListener('pointerdown', outside, true);
		document.addEventListener('focusin', outside);
		document.addEventListener('scroll', position, true);
		window.addEventListener('resize', position);
		return () => {
			document.removeEventListener('pointerdown', outside, true);
			document.removeEventListener('focusin', outside);
			document.removeEventListener('scroll', position, true);
			window.removeEventListener('resize', position);
		};
	});
</script>

<div bind:this={root} onkeydown={keydown} role="presentation">
	<button bind:this={trigger} {id} type="button" {disabled} class="trigger" aria-label={`${label}: ${selectedLabel}`}
		aria-haspopup="menu" aria-expanded={open} aria-controls={open ? `${id}-menu` : undefined}
		onclick={() => open ? close() : void show()}>
		<span>{selectedLabel}</span>
		<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg>
	</button>
	{#if open}
		<div bind:this={panel} id={`${id}-menu`} role="menu" aria-label={label} class="floating-surface menu"
			style:left={`${left}px`} style:top={`${top}px`} style:width={`${width}px`} style:max-height={`${height}px`}>
			{#each options as option (option.value)}
				<button type="button" role="menuitemradio" aria-checked={value === option.value} tabindex="-1"
					class="option" onclick={() => choose(option.value)}>
					<span>{option.label}</span>
					{#if value === option.value}<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="m5 12 4 4L19 6" /></svg>{/if}
				</button>
			{/each}
		</div>
	{/if}
</div>

<style>
	.trigger { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 8px; border: 1px solid var(--color-surface-border); border-radius: 6px; background: var(--color-surface-700); color: var(--color-surface-text); font-size: 12px; cursor: pointer; }
	.trigger:hover:not(:disabled) { background: var(--color-surface-600); }
	.trigger:disabled { opacity: 0.5; cursor: not-allowed; }
	.trigger:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	.menu { position: fixed; z-index: 12000; box-sizing: border-box; overflow-y: auto; overscroll-behavior: contain; padding: 4px; border: 1px solid var(--color-surface-border); border-radius: 8px; box-shadow: 0 8px 24px #0003; }
	.option { display: flex; align-items: center; justify-content: space-between; gap: 12px; width: 100%; padding: 9px 10px; border: 0; border-radius: 4px; background: transparent; color: var(--color-surface-text); text-align: start; font-size: 13px; cursor: pointer; }
	.option:hover, .option:focus-visible { background: var(--color-surface-700); outline: 2px solid var(--color-primary-500); outline-offset: -2px; }
	.option[aria-checked='true'] { color: var(--color-primary-400); }
	svg { flex-shrink: 0; }
</style>
