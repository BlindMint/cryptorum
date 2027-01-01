<script lang="ts">
	let { label, value, options, columns, disabled = false, onchange }: {
		label: string;
		value: string;
		options: readonly { id: string; name: string; title?: string; style?: string }[];
		columns?: number;
		disabled?: boolean;
		onchange: (value: string) => void;
	} = $props();
</script>

<div
	class="chips"
	class:grid-chips={Boolean(columns)}
	style:grid-template-columns={columns ? `repeat(${columns}, minmax(0, 1fr))` : undefined}
	role="group"
	aria-label={label}
>
	{#each options as option (option.id)}
		<button
			type="button"
			{disabled}
			title={option.title}
			style={option.style}
			aria-pressed={value === option.id}
			onclick={() => onchange(option.id)}
		>
			{option.name}
		</button>
	{/each}
</div>

<style>
	.chips { display: flex; flex-wrap: wrap; gap: 6px; }
	.chips.grid-chips { display: grid; }
	button { flex: 1 1 auto; min-width: 0; padding: 7px 10px; border: 1px solid var(--color-surface-border); border-radius: 6px; background: transparent; color: var(--color-surface-text); font-size: 12px; font-weight: 500; line-height: 1.3; text-align: center; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; cursor: pointer; transition: border-color 140ms ease, background-color 140ms ease, color 140ms ease; }
	button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-primary-500) 65%, var(--color-surface-border)); background: color-mix(in srgb, var(--color-primary-500) 6%, transparent); }
	button[aria-pressed="true"] { border-color: color-mix(in srgb, var(--color-primary-500) 75%, transparent); background: color-mix(in srgb, var(--color-primary-500) 14%, transparent); color: var(--color-primary-300); }
	button:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	button:disabled { opacity: 0.45; cursor: not-allowed; }
	@media (prefers-reduced-motion: reduce) { button { transition: none; } }
</style>
