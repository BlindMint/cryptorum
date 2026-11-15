<script lang="ts">
	let { label, description, checked, disabled = false, onchange }: {
		label: string;
		description?: string;
		checked: boolean;
		disabled?: boolean;
		onchange: (checked: boolean) => void;
	} = $props();
</script>

<button type="button" role="switch" aria-label={label} aria-checked={checked} {disabled}
	class="reader-switch" onclick={() => onchange(!checked)}>
	<span class="copy"><span>{label}</span>{#if description}<span class="description">{description}</span>{/if}</span>
	<span class="settings-switch-track" data-checked={checked} aria-hidden="true"></span>
</button>

<style>
	.reader-switch { display: flex; align-items: center; justify-content: space-between; gap: 16px; width: 100%; min-height: 48px; padding: 8px; border: 0; border-radius: 12px; background: transparent; color: var(--color-surface-text); text-align: start; font-size: 13px; line-height: 1.4; cursor: pointer; transition: background-color 180ms ease; }
	.copy { display: grid; gap: 4px; min-width: 0; }
	.description { font-size: 11px; color: var(--color-surface-text-muted); }
	.reader-switch:hover:not(:disabled) { background: color-mix(in srgb, var(--color-primary-500) 8%, transparent); }
	.reader-switch:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	.reader-switch:disabled { opacity: 0.45; cursor: not-allowed; }
	@media (prefers-reduced-motion: reduce) { .reader-switch { transition: none; } }
</style>
