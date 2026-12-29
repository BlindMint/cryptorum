<script lang="ts">
	import { tick } from 'svelte';

	interface Props {
		currentPage: number;
		totalPages: number;
		disabled?: boolean;
		canPrev?: boolean;
		canNext?: boolean;
		labelOverride?: string;
		onPrev: () => void;
		onNext: () => void;
		onJump?: (page: number) => void;
	}

	let {
		currentPage,
		totalPages,
		disabled = false,
		canPrev,
		canNext,
		labelOverride = '',
		onPrev,
		onNext,
		onJump
	}: Props = $props();

	let editingPage = $state(false);
	let pageInput = $state('');
	let inputEl = $state<HTMLInputElement | null>(null);

	let prevDisabled = $derived(disabled || (canPrev !== undefined ? !canPrev : currentPage <= 1));
	let nextDisabled = $derived(
		disabled || (canNext !== undefined ? !canNext : totalPages > 0 && currentPage >= totalPages)
	);
	let allowJump = $derived(Boolean(onJump && !labelOverride && totalPages > 0));

	async function startPageJump() {
		if (!allowJump || disabled) return;
		pageInput = String(currentPage);
		editingPage = true;
		await tick();
		inputEl?.focus();
		inputEl?.select();
	}

	function commitPageJump() {
		if (!editingPage) return;
		editingPage = false;
		const parsed = Number.parseInt(pageInput.trim(), 10);
		if (!Number.isFinite(parsed) || parsed < 1) return;
		const clamped = totalPages > 0 ? Math.min(totalPages, parsed) : parsed;
		if (clamped !== currentPage) {
			onJump?.(clamped);
		}
	}

	function handleInputKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter') {
			event.preventDefault();
			commitPageJump();
		} else if (event.key === 'Escape') {
			event.preventDefault();
			event.stopPropagation();
			editingPage = false;
		}
	}
</script>

<div class="reader-page-stepper">
	<button
		type="button"
		class="stepper-btn"
		disabled={prevDisabled}
		onclick={onPrev}
		title="Previous page"
		aria-label="Previous page"
	>
		<svg class="stepper-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
			<polyline points="15 18 9 12 15 6"></polyline>
		</svg>
	</button>

	{#if editingPage}
		<div class="stepper-input-wrap">
			<input
				bind:this={inputEl}
				type="text"
				inputmode="numeric"
				pattern="[0-9]*"
				bind:value={pageInput}
				class="stepper-input"
				aria-label="Jump to page number"
				onblur={commitPageJump}
				onkeydown={handleInputKeydown}
			/>
			<span class="stepper-total">/ {totalPages}</span>
		</div>
	{:else if allowJump}
		<button
			type="button"
			class="stepper-readout clickable"
			onclick={startPageJump}
			title="Click to jump to a page"
			aria-label={`Page ${currentPage} of ${totalPages}. Click to jump to a page`}
		>
			<span class="stepper-current">{currentPage}</span>
			<span class="stepper-sep">/</span>
			<span class="stepper-total">{totalPages}</span>
		</button>
	{:else}
		<span class="stepper-readout">
			{#if labelOverride}
				<span class="stepper-current">{labelOverride}</span>
			{:else}
				<span class="stepper-current">{currentPage}</span>
				{#if totalPages > 0}
					<span class="stepper-sep">/</span>
					<span class="stepper-total">{totalPages}</span>
				{/if}
			{/if}
		</span>
	{/if}

	<button
		type="button"
		class="stepper-btn"
		disabled={nextDisabled}
		onclick={onNext}
		title="Next page"
		aria-label="Next page"
	>
		<svg class="stepper-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
			<polyline points="9 18 15 12 9 6"></polyline>
		</svg>
	</button>
</div>

<style>
	.reader-page-stepper {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		flex-shrink: 0;
	}

	.stepper-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 36px;
		border: 1px solid transparent;
		border-radius: 7px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		cursor: pointer;
		transition: background-color 0.15s ease, color 0.15s ease;
	}

	.stepper-btn:hover:not(:disabled) {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.stepper-btn:focus-visible {
		outline: 2px solid var(--color-primary-500, #f97316);
		outline-offset: 1px;
	}

	.stepper-btn:disabled {
		opacity: 0.3;
		cursor: not-allowed;
	}

	.stepper-icon {
		width: 16px;
		height: 16px;
	}

	.stepper-readout {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 4px 6px;
		border: 1px solid transparent;
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		font-variant-numeric: tabular-nums;
		line-height: 1.2;
		white-space: nowrap;
	}

	.stepper-readout.clickable {
		cursor: pointer;
		transition: background-color 0.15s ease, border-color 0.15s ease;
	}

	.stepper-readout.clickable:hover {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		border-color: var(--color-surface-border, rgba(55, 65, 81, 0.6));
	}

	.stepper-readout.clickable:focus-visible {
		outline: 2px solid var(--color-primary-500, #f97316);
		outline-offset: 1px;
	}

	.stepper-current {
		font-weight: 600;
		color: var(--color-surface-text, #e2e8f0);
	}

	.stepper-sep,
	.stepper-total {
		color: var(--color-surface-text-muted, #94a3b8);
	}

	.stepper-input-wrap {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 2px 4px;
		font-size: 13px;
		font-variant-numeric: tabular-nums;
	}

	.stepper-input {
		width: 48px;
		padding: 2px 6px;
		border: 1px solid var(--color-primary-500, #f97316);
		border-radius: 5px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.9));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		font-variant-numeric: tabular-nums;
		text-align: center;
		outline: none;
	}

	@media (max-width: 768px) {
		.stepper-btn {
			width: 34px;
			height: 40px;
		}
	}
</style>
