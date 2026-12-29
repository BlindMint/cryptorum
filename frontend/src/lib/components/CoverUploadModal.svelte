<script lang="ts">
	import BookCoverFrame from '$lib/components/BookCoverFrame.svelte';
	import { getCoverThumbUrl } from '$lib/utils/covers';
	import { comicSpreadFallbackOptions } from '$lib/utils/metadata-edit';
	import {
		imageFileFromClipboard,
		imageFileFromDataTransfer,
		imageFileFromList
	} from '$lib/utils/cover-upload';

	interface Props {
		bookId: number;
		coverPath?: string | null;
		coverUpdatedOn?: number;
		previewSrc?: string | null;
		format?: string;
		title?: string;
		isComic?: boolean;
		comicSpreadFallback?: string;
		onComicSpreadFallbackChange?: (value: string) => void;
		onRegenerateCover?: () => void | Promise<void>;
		regeneratingCover?: boolean;
		customCover?: boolean;
		onResetCover?: () => void | Promise<void>;
		resetBusy?: boolean;
		onClose: () => void;
		onSelected: (file: File) => void;
	}

	let {
		bookId,
		coverPath = null,
		coverUpdatedOn,
		previewSrc = null,
		format,
		title = 'book',
		isComic = false,
		comicSpreadFallback = 'inherit',
		onComicSpreadFallbackChange,
		onRegenerateCover,
		regeneratingCover = false,
		customCover = false,
		onResetCover,
		resetBusy = false,
		onClose,
		onSelected
	}: Props = $props();

	let fileInput: HTMLInputElement | null = $state(null);
	let dragging = $state(false);
	let dragDepth = $state(0);
	let error = $state('');
	let currentPreview = $derived(
		previewSrc || (coverPath ? getCoverThumbUrl(bookId, 'medium', coverUpdatedOn) : null)
	);
	let showGenerationSection = $derived(
		Boolean(onRegenerateCover || (isComic && onComicSpreadFallbackChange) || (customCover && onResetCover))
	);

	$effect(() => {
		function onPaste(event: ClipboardEvent) {
			const file = imageFileFromClipboard(event);
			if (file) {
				event.preventDefault();
				selectFile(file);
				return;
			}
			const items = Array.from(event.clipboardData?.items || []);
			const hasFiles = Boolean(event.clipboardData?.files?.length) || items.some((item) => item.kind === 'file');
			if (hasFiles) error = 'Clipboard does not contain an image.';
		}
		window.addEventListener('paste', onPaste);
		return () => window.removeEventListener('paste', onPaste);
	});

	function openFilePicker() {
		fileInput?.click();
	}

	function handleFileInput(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = imageFileFromList(input.files);
		input.value = '';
		if (!file) {
			error = 'Choose an image file.';
			return;
		}
		selectFile(file);
	}

	function handleDragEnter(event: DragEvent) {
		event.preventDefault();
		dragDepth += 1;
		dragging = true;
	}

	function handleDragOver(event: DragEvent) {
		event.preventDefault();
		if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
	}

	function handleDragLeave(event: DragEvent) {
		event.preventDefault();
		dragDepth = Math.max(0, dragDepth - 1);
		if (dragDepth === 0) dragging = false;
	}

	function handleDrop(event: DragEvent) {
		event.preventDefault();
		dragDepth = 0;
		dragging = false;
		const file = imageFileFromDataTransfer(event.dataTransfer);
		if (!file) {
			error = 'Drop an image file.';
			return;
		}
		selectFile(file);
	}

	function selectFile(file: File) {
		error = '';
		onSelected(file);
		onClose();
	}

	function handleWindowKeydown(event: KeyboardEvent) {
		if (event.key === 'Escape') {
			event.preventDefault();
			onClose();
		}
	}
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<div
	class="fixed inset-0 z-[60] flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm"
	role="dialog"
	aria-modal="true"
	aria-label="Edit cover"
	tabindex="-1"
	onclick={(event) => {
		if (event.target === event.currentTarget) onClose();
	}}
	onkeydown={(event) => {
		if (event.key === 'Escape') onClose();
	}}
>
	<div class="flex max-h-[90dvh] w-full max-w-lg flex-col overflow-hidden rounded-xl border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
		<div class="flex items-start justify-between gap-4 border-b border-[var(--color-surface-border)] px-5 py-4">
			<div>
				<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">Edit Cover</h2>
				<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">
					Upload a custom image or regenerate from the source file.
				</p>
			</div>
			<button type="button" onclick={onClose} class="rounded-lg p-2 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)]" aria-label="Close">
				<svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
				</svg>
			</button>
		</div>

		<div class="min-h-0 flex-1 overflow-y-auto p-5">
			{#if currentPreview}
				<div class="mb-4 flex justify-center">
					<BookCoverFrame
						src={currentPreview}
						alt={title}
						{format}
						mode="contain"
						frameClass="h-28 w-[4.7rem]"
					/>
				</div>
			{/if}

			<input bind:this={fileInput} type="file" accept="image/jpeg,image/png,image/gif,image/webp" class="hidden" onchange={handleFileInput} />

			<div
				role="button"
				tabindex="0"
				class="flex w-full flex-col items-center justify-center rounded-xl border-2 border-dashed px-4 py-7 text-center transition-colors duration-200 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] focus-visible:ring-offset-2 focus-visible:ring-offset-[var(--color-surface-overlay)] {dragging ? 'border-[var(--color-primary-400)] bg-[var(--color-primary-500)]/12' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] hover:border-[var(--color-primary-500)]/55 hover:bg-[var(--color-surface-700)]'} cursor-pointer"
				onclick={openFilePicker}
				onkeydown={(event) => {
					if (event.key === 'Enter' || event.key === ' ') {
						event.preventDefault();
						openFilePicker();
					}
				}}
				ondragenter={handleDragEnter}
				ondragover={handleDragOver}
				ondragleave={handleDragLeave}
				ondrop={handleDrop}
			>
				<svg class="mb-2.5 h-7 w-7 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
				</svg>
				<p class="text-sm font-medium text-[var(--color-surface-text)]">
					{dragging ? 'Drop image to use' : 'Drop an image here'}
				</p>
				<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">or click Browse, or press Ctrl+V to paste</p>
				<span
					class="mt-3 inline-flex rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-3 py-1.5 text-sm font-medium text-[var(--color-surface-text)]"
				>
					Browse
				</span>
			</div>

			{#if error}
				<p class="mt-3 text-sm text-red-400">{error}</p>
			{/if}

			{#if showGenerationSection}
				<div class="mt-5 space-y-3 border-t border-[var(--color-surface-border)] pt-4">
					{#if isComic && onComicSpreadFallbackChange}
						<div class="flex flex-col gap-1.5 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
							<label class="text-sm font-medium text-[var(--color-surface-text-muted)]" for="edit-cover-comic-fallback">
								Wide comic fallback
							</label>
							<select
								id="edit-cover-comic-fallback"
								value={comicSpreadFallback}
								onchange={(event) => onComicSpreadFallbackChange?.(event.currentTarget.value)}
								class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)] sm:w-52"
							>
								{#each comicSpreadFallbackOptions as option}
									<option value={option.value} class="bg-[var(--color-surface-base)] text-[var(--color-surface-text)]">{option.label}</option>
								{/each}
							</select>
						</div>
					{/if}

					<div class="flex flex-wrap items-center gap-2">
						{#if onRegenerateCover}
							<button
								type="button"
								onclick={() => void onRegenerateCover?.()}
								disabled={regeneratingCover}
								class="group inline-flex flex-1 items-center justify-center rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-700)] px-3 py-2 text-sm font-medium text-[var(--color-surface-text)] transition-all duration-200 ease-out hover:-translate-y-px hover:bg-[var(--color-surface-600)] hover:shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] focus-visible:ring-offset-2 focus-visible:ring-offset-[var(--color-surface-overlay)] disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:translate-y-0"
							>
								{#if regeneratingCover}
									<svg class="mr-2 h-4 w-4 animate-spin" fill="none" viewBox="0 0 24 24" aria-hidden="true">
										<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
										<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z"></path>
									</svg>
									Regenerating...
								{:else}
									<svg class="mr-2 h-4 w-4 transition-transform duration-200 ease-out group-hover:-rotate-45 group-hover:scale-110" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
									</svg>
									Regenerate Cover
								{/if}
							</button>
						{/if}
						{#if customCover && onResetCover}
							<button
								type="button"
								onclick={() => void onResetCover?.()}
								disabled={resetBusy || regeneratingCover}
								class="inline-flex items-center justify-center rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-sm font-medium text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] disabled:cursor-not-allowed disabled:opacity-50"
							>
								Reset Cover
							</button>
						{/if}
					</div>
				</div>
			{/if}
		</div>

		<div class="flex items-center justify-end gap-2 border-t border-[var(--color-surface-border)] px-5 py-3.5">
			<button
				type="button"
				onclick={onClose}
				class="rounded-lg px-4 py-2 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:bg-[var(--color-surface-700)]"
			>
				Close
			</button>
		</div>
	</div>
</div>
