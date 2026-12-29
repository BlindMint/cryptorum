<script lang="ts">
	import BookCoverFrame from '$lib/components/BookCoverFrame.svelte';
	import PathDisplay from '$lib/components/PathDisplay.svelte';
	import { getCoverThumbUrl } from '$lib/utils/covers';
	import { getFormatDisplayLabel, getPreferredBookFormat, uniqueBookFormats } from '$lib/utils/book-formats';
	import { parseAuthors } from '$lib/utils/metadata-edit';

	interface Props {
		book: any;
		files?: any[];
		positionLabel?: string;
		framed?: boolean;
		showCoverActions?: boolean;
		coverActionLabel?: string;
		coverActionBusy?: boolean;
		coverSrc?: string | null;
		customCover?: boolean;
		regeneratingCover?: boolean;
		onEditCover?: () => void;
		onResetCover?: () => void;
		onRegenerateCover?: () => void;
	}

	let {
		book,
		files = [],
		positionLabel = '',
		framed = true,
		showCoverActions = false,
		coverActionLabel = 'Edit',
		coverActionBusy = false,
		coverSrc,
		customCover,
		regeneratingCover = false,
		onEditCover,
		onResetCover,
		onRegenerateCover
	}: Props = $props();

	let frameSrc = $derived(
		coverSrc !== undefined
			? coverSrc
			: book?.cover_path
				? getCoverThumbUrl(book.id, 'large', book.cover_updated_on)
				: null
	);
	let showReset = $derived(customCover ?? book?.cover_source === 'custom');
	let coverFormat = $derived(book?.format || book?.resume_format || getPreferredBookFormat(files));

	function getPrimaryFilePath(): string {
		return files[0]?.path || '';
	}
</script>

<aside class="space-y-4 {framed ? 'rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-4' : ''}">
	<div class="relative mx-auto w-full max-w-[12rem]">
		<BookCoverFrame
			src={frameSrc}
			alt={book?.title || 'Book cover'}
			format={coverFormat}
			mode="contain"
			frameClass="aspect-[2/3] w-full"
			loading="eager"
		/>
		{#if showCoverActions}
			<div class="absolute bottom-2 right-2 z-20 flex items-center gap-1.5">
				{#if onRegenerateCover}
					<button
						type="button"
						onclick={onRegenerateCover}
						disabled={coverActionBusy || regeneratingCover}
						title={regeneratingCover ? 'Regenerating cover...' : 'Regenerate cover'}
						aria-label={regeneratingCover ? 'Regenerating cover' : 'Regenerate cover'}
						class="group inline-flex h-7 w-7 items-center justify-center rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-900)]/90 text-[var(--color-surface-text)] shadow-lg backdrop-blur transition-all duration-200 ease-out hover:-translate-y-px hover:bg-[var(--color-surface-800)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] disabled:opacity-50 disabled:hover:translate-y-0"
					>
						<svg class="h-3.5 w-3.5 {regeneratingCover ? 'animate-spin' : 'transition-transform duration-200 ease-out group-hover:-rotate-45'}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
						</svg>
					</button>
				{/if}
				{#if showReset && onResetCover}
					<button
						type="button"
						onclick={onResetCover}
						disabled={coverActionBusy}
						class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-900)]/90 px-2 py-1 text-xs font-semibold text-[var(--color-surface-text)] shadow-lg backdrop-blur transition-all duration-200 ease-out hover:-translate-y-px hover:bg-[var(--color-surface-800)] disabled:opacity-50 disabled:hover:translate-y-0"
					>
						Reset
					</button>
				{/if}
				{#if onEditCover}
					<button
						type="button"
						onclick={onEditCover}
						disabled={coverActionBusy}
						class="cover-accent-action rounded-full px-2 py-1 text-xs font-semibold shadow-lg backdrop-blur transition-all duration-200 ease-out hover:-translate-y-px disabled:opacity-50 disabled:hover:translate-y-0"
					>
						{coverActionLabel}
					</button>
				{/if}
			</div>
		{/if}
	</div>

	<div class="space-y-2">
		{#if positionLabel}
			<div class="text-xs font-medium uppercase tracking-[0.12em] text-[var(--color-primary-400)]">{positionLabel}</div>
		{/if}
		<div>
			<h2 class="break-words text-lg font-semibold text-[var(--color-surface-text)]">{book?.title || 'Untitled'}</h2>
			<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">{parseAuthors(book?.authors || '[]').join(', ')}</p>
		</div>
	</div>

	<div class="space-y-3 text-sm">
		{#if uniqueBookFormats(files).length > 0}
			<div>
				<div class="mb-1 text-xs uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Formats</div>
				<div class="flex flex-wrap gap-1.5">
					{#each uniqueBookFormats(files) as format}
						<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-2 py-0.5 text-xs font-medium uppercase text-[var(--color-surface-text)]">
							{getFormatDisplayLabel(format)}
						</span>
					{/each}
				</div>
			</div>
		{/if}

		{#if book?.series}
			<div>
				<div class="text-xs uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Series</div>
				<div class="mt-1 text-[var(--color-surface-text)]">{book.series}</div>
			</div>
		{/if}

		{#if getPrimaryFilePath()}
			<div>
				<div class="text-xs uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Path</div>
				<PathDisplay path={getPrimaryFilePath()} libraryPaths={book?.library_paths || []} className="mt-1" />
			</div>
		{/if}
	</div>
</aside>
