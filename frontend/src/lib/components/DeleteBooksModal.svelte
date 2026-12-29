<script lang="ts">
	interface Props {
		open: boolean;
		count?: number;
		bookTitle?: string;
		busy?: boolean;
		error?: string;
		onCancel: () => void;
		onConfirm: (options: { suppress: boolean }) => void | Promise<void>;
	}

	let {
		open,
		count = 1,
		bookTitle = '',
		busy = false,
		error = '',
		onCancel,
		onConfirm
	}: Props = $props();

	let suppress = $state(true);

	$effect(() => {
		if (open) {
			suppress = true;
		}
	});

	let isBulk = $derived(count > 1);
	let heading = $derived(isBulk ? `Remove ${count.toLocaleString()} Books` : 'Remove Book');
	let subjectLabel = $derived(
		isBulk
			? `${count.toLocaleString()} selected books`
			: bookTitle
				? `"${bookTitle}"`
				: 'this book'
	);

	function handleKeydown(event: KeyboardEvent) {
		if (!open || busy) return;
		if (event.key === 'Escape') {
			event.preventDefault();
			onCancel();
		}
	}
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
	<div
		class="fixed inset-0 z-[70] flex items-center justify-center bg-black/65 p-4 backdrop-blur-sm"
		role="dialog"
		aria-modal="true"
		aria-labelledby="delete-books-modal-title"
		tabindex="-1"
		onclick={(event) => {
			if (!busy && event.target === event.currentTarget) onCancel();
		}}
		onkeydown={(event) => {
			if (!busy && event.key === 'Escape') onCancel();
		}}
	>
		<div class="flex max-h-[90dvh] w-full max-w-md flex-col overflow-hidden rounded-xl border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
			<div class="flex items-start justify-between gap-4 border-b border-[var(--color-surface-border)] px-5 py-4">
				<div class="min-w-0">
					<h2 id="delete-books-modal-title" class="text-lg font-semibold text-[var(--color-surface-text)]">{heading}</h2>
					<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">
						Remove {subjectLabel} and reading history from Cryptorum. Files on disk are never deleted.
					</p>
				</div>
				<button
					type="button"
					onclick={onCancel}
					disabled={busy}
					class="rounded-lg p-2 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)] disabled:opacity-50"
					aria-label="Close"
				>
					<svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
					</svg>
				</button>
			</div>

			<div class="space-y-3 p-5">
				<div role="radiogroup" aria-label="Removal behavior" class="space-y-2.5">
					<label
						class="flex cursor-pointer items-start gap-3 rounded-lg border p-3 transition-colors {suppress ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] hover:border-[var(--color-surface-500)]'}"
					>
						<input
							type="radio"
							name="delete-book-suppress"
							checked={suppress}
							onchange={() => (suppress = true)}
							disabled={busy}
							class="mt-0.5 h-4 w-4 accent-[var(--color-primary-500)]"
						/>
						<span class="min-w-0 flex-1">
							<span class="block text-sm font-medium text-[var(--color-surface-text)]">
								Prevent re-importing on future scans
							</span>
							<span class="mt-0.5 block text-xs leading-relaxed text-[var(--color-surface-text-muted)]">
								Remembers the file hash so rescans skip it. You can allow it again later under Settings &rarr; General &rarr; Removed Books.
							</span>
						</span>
					</label>

					<label
						class="flex cursor-pointer items-start gap-3 rounded-lg border p-3 transition-colors {!suppress ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] hover:border-[var(--color-surface-500)]'}"
					>
						<input
							type="radio"
							name="delete-book-suppress"
							checked={!suppress}
							onchange={() => (suppress = false)}
							disabled={busy}
							class="mt-0.5 h-4 w-4 accent-[var(--color-primary-500)]"
						/>
						<span class="min-w-0 flex-1">
							<span class="block text-sm font-medium text-[var(--color-surface-text)]">
								Allow re-import on next scan
							</span>
							<span class="mt-0.5 block text-xs leading-relaxed text-[var(--color-surface-text-muted)]">
								Removes the database entry now, but the next library scan will import it again if the file is still present.
							</span>
						</span>
					</label>
				</div>

				{#if error}
					<p class="rounded-lg border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300" role="alert">
						{error}
					</p>
				{/if}
			</div>

			<div class="flex items-center justify-end gap-2 border-t border-[var(--color-surface-border)] px-5 py-3.5">
				<button
					type="button"
					onclick={onCancel}
					disabled={busy}
					class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-4 py-2 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:bg-[var(--color-surface-600)] disabled:opacity-50"
				>
					Cancel
				</button>
				<button
					type="button"
					onclick={() => void onConfirm({ suppress })}
					disabled={busy}
					class="inline-flex items-center rounded-lg border border-red-500/50 bg-red-600 px-4 py-2 text-sm font-semibold text-white transition-colors hover:bg-red-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-red-400 focus-visible:ring-offset-2 focus-visible:ring-offset-[var(--color-surface-overlay)] disabled:cursor-not-allowed disabled:opacity-50"
				>
					{busy ? 'Removing...' : isBulk ? `Remove ${count.toLocaleString()} Books` : 'Remove from Library'}
				</button>
			</div>
		</div>
	</div>
{/if}
