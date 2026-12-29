<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { filterPanelWidth } from '$lib/stores';
	import {
		fuzzyFilterIndicesWithExports,
		getLoadedBloodWasm,
		loadBloodWasm,
		naturalSortIndicesWithExports,
		type BloodWasmExports
	} from '$lib/utils/blood-wasm';
	import { lenientSearchMatch } from '$lib/utils/search';

	type FilterMode = 'AND' | 'OR' | 'NOT';
	type FilterOptionSort = 'count' | 'alpha';
	type FilterOption = { name: string; value?: string; book_count?: number };
	type StatusFilterOption = { value: string; label: string };

	type Props = {
		authors: FilterOption[];
		series: FilterOption[];
		tags: FilterOption[];
		formats: FilterOption[];
		publishers: FilterOption[];
		languages: FilterOption[];
		filterMode: FilterMode;
		valueFilterMode: FilterMode;
		hasActiveFilters: boolean;
		onClose: () => void;
		onClear: () => void;
		onSetFilterMode: (mode: FilterMode) => void;
		onSetValueFilterMode: (mode: FilterMode) => void;
		onToggleAuthor: (value: string) => void;
		onToggleSeries: (value: string) => void;
		onToggleTag: (value: string) => void;
		onToggleFormat: (value: string) => void;
		onTogglePublisher: (value: string) => void;
		onToggleLanguage: (value: string) => void;
		onToggleStatus: (value: string) => void;
		isAuthorSelected: (value: string) => boolean;
		isSeriesSelected: (value: string) => boolean;
		isTagSelected: (value: string) => boolean;
		isFormatSelected: (value: string) => boolean;
		isPublisherSelected: (value: string) => boolean;
		isLanguageSelected: (value: string) => boolean;
		isStatusSelected: (value: string) => boolean;
		loading?: boolean;
		open?: boolean;
		showBackdrop?: boolean;
	};

	let {
		authors,
		series,
		tags,
		formats,
		publishers,
		languages,
		filterMode,
		valueFilterMode,
		hasActiveFilters,
		onClose,
		onClear,
		onSetFilterMode,
		onSetValueFilterMode,
		onToggleAuthor,
		onToggleSeries,
		onToggleTag,
		onToggleFormat,
		onTogglePublisher,
		onToggleLanguage,
		onToggleStatus,
		isAuthorSelected,
		isSeriesSelected,
		isTagSelected,
		isFormatSelected,
		isPublisherSelected,
		isLanguageSelected,
		isStatusSelected,
		loading = false,
		open = true,
		showBackdrop = false
	}: Props = $props();

	const FILTER_MODES: FilterMode[] = ['AND', 'OR', 'NOT'];
	const FILTER_OPTION_SORTS: { value: FilterOptionSort; label: string }[] = [
		{ value: 'alpha', label: 'A-Z' },
		{ value: 'count', label: 'Count' }
	];
	const STATUS_FILTER_OPTIONS: StatusFilterOption[] = [
		{ value: 'unread', label: 'Unread' },
		{ value: 'reading', label: 'Reading' },
		{ value: 'finished', label: 'Finished' }
	];
	const OPTION_RENDER_STEP = 100;
	const filterOptionCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

	let showSettings = $state(false);
	let wasmExports = $state<BloodWasmExports | null>(getLoadedBloodWasm());
	let filterOptionSort = $state<FilterOptionSort>('alpha');
	let authorsOpen = $state(true);
	let seriesOpen = $state(true);
	let tagsOpen = $state(true);
	let formatsOpen = $state(true);
	let publishersOpen = $state(false);
	let languagesOpen = $state(false);
	let authorSearch = $state('');
	let seriesSearch = $state('');
	let tagSearch = $state('');
	let formatSearch = $state('');
	let publisherSearch = $state('');
	let languageSearch = $state('');
	let authorRenderLimit = $state(OPTION_RENDER_STEP);
	let seriesRenderLimit = $state(OPTION_RENDER_STEP);
	let tagRenderLimit = $state(OPTION_RENDER_STEP);
	let formatRenderLimit = $state(OPTION_RENDER_STEP);
	let publisherRenderLimit = $state(OPTION_RENDER_STEP);
	let languageRenderLimit = $state(OPTION_RENDER_STEP);
	let isResizing = $state(false);
	let activeResizePointerId: number | null = null;
	let tooltip = $state<{ text: string; top: number; right: number } | null>(null);
	let tooltipTimer: number | null = null;

	$effect(() => { authorSearch; authorRenderLimit = OPTION_RENDER_STEP; });
	$effect(() => { seriesSearch; seriesRenderLimit = OPTION_RENDER_STEP; });
	$effect(() => { tagSearch; tagRenderLimit = OPTION_RENDER_STEP; });
	$effect(() => { formatSearch; formatRenderLimit = OPTION_RENDER_STEP; });
	$effect(() => { publisherSearch; publisherRenderLimit = OPTION_RENDER_STEP; });
	$effect(() => { languageSearch; languageRenderLimit = OPTION_RENDER_STEP; });

	let visibleAuthors = $derived(open && authorsOpen ? visibleFilterOptions(authors, authorSearch, filterOptionSort) : []);
	let visibleSeries = $derived(open && seriesOpen ? visibleFilterOptions(series, seriesSearch, filterOptionSort) : []);
	let visibleTags = $derived(open && tagsOpen ? visibleFilterOptions(tags, tagSearch, filterOptionSort) : []);
	let visibleFormats = $derived(open && formatsOpen ? visibleFilterOptions(formats, formatSearch, filterOptionSort) : []);
	let visiblePublishers = $derived(open && publishersOpen ? visibleFilterOptions(publishers, publisherSearch, filterOptionSort) : []);
	let visibleLanguages = $derived(open && languagesOpen ? visibleFilterOptions(languages, languageSearch, filterOptionSort) : []);

	let renderedAuthors = $derived(sliceFilterOptions(visibleAuthors, authorRenderLimit, (option) => isAuthorSelected(filterOptionValue(option)) || isAuthorSelected(option.name)));
	let renderedSeries = $derived(sliceFilterOptions(visibleSeries, seriesRenderLimit, (option) => isSeriesSelected(option.name)));
	let renderedTags = $derived(sliceFilterOptions(visibleTags, tagRenderLimit, (option) => isTagSelected(option.name)));
	let renderedFormats = $derived(sliceFilterOptions(visibleFormats, formatRenderLimit, (option) => isFormatSelected(option.name)));
	let renderedPublishers = $derived(sliceFilterOptions(visiblePublishers, publisherRenderLimit, (option) => isPublisherSelected(option.name)));
	let renderedLanguages = $derived(sliceFilterOptions(visibleLanguages, languageRenderLimit, (option) => isLanguageSelected(option.name)));

	function getModeIndex(mode: FilterMode): number {
		return FILTER_MODES.indexOf(mode);
	}

	function sortedFilterOptions<T extends FilterOption>(options: T[], sort: FilterOptionSort): T[] {
		if (sort === 'count' || options.length <= 1) return options;
		if (wasmExports) {
			const order = naturalSortIndicesWithExports(
				wasmExports,
				options.map((option) => option.name)
			);
			if (order) {
				return order.map((idx) => options[idx]);
			}
		}
		return [...options].sort((a, b) => filterOptionCollator.compare(a.name, b.name));
	}

	function sliceFilterOptions<T extends FilterOption>(
		options: T[],
		limit: number,
		isSelected: (option: T) => boolean
	): T[] {
		if (options.length <= limit) return options;
		const head = options.slice(0, limit);
		const extraSelected: T[] = [];
		for (let i = limit; i < options.length; i++) {
			if (isSelected(options[i])) {
				extraSelected.push(options[i]);
			}
		}
		return extraSelected.length > 0 ? [...extraSelected, ...head] : head;
	}

	function visibleFilterOptions<T extends FilterOption>(options: T[], query: string, sort: FilterOptionSort): T[] {
		const trimmed = query.trim();
		let filtered: T[];
		if (!trimmed) {
			filtered = options;
		} else if (wasmExports && options.length > 0) {
			const matchedIndices = fuzzyFilterIndicesWithExports(
				wasmExports,
				trimmed,
				options.map((option) => option.name)
			);
			filtered = matchedIndices
				? matchedIndices.map((idx) => options[idx])
				: options.filter((option) => lenientSearchMatch(trimmed, option.name));
		} else {
			filtered = options.filter((option) => lenientSearchMatch(trimmed, option.name));
		}
		return sortedFilterOptions(filtered, sort);
	}

	function filterOptionValue(option: FilterOption): string {
		return option.value || option.name;
	}

	function statusChipClass(value: string, selected: boolean): string {
		if (!selected) {
			return 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text-muted)] hover:border-[var(--color-primary-500)]/60 hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]';
		}
		if (value === 'reading') {
			return 'border-blue-500/60 bg-blue-500/20 text-blue-200 hover:bg-blue-500/30';
		}
		if (value === 'finished') {
			return 'border-emerald-500/60 bg-emerald-500/20 text-emerald-200 hover:bg-emerald-500/30';
		}
		return 'border-[var(--color-primary-500)]/60 bg-[var(--color-primary-500)]/20 text-[var(--color-surface-text)] hover:bg-[var(--color-primary-500)]/30';
	}

	function filterRowClass(selected: boolean, extra = ''): string {
		const selectedClasses = 'filter-option-selected border-l-2 border-[var(--color-primary-400)] bg-[var(--color-primary-500)]/25 hover:bg-[var(--color-primary-500)]/35';
		const unselectedClasses = 'border-l-2 border-transparent';
		return `filter-option-row grid w-full items-center gap-2 px-3 py-1.5 text-left text-sm text-[var(--color-surface-text)] transition-colors ${selected ? selectedClasses : unselectedClasses} ${extra}`;
	}

	function countClass(selected: boolean): string {
		return selected
			? 'text-xs font-semibold text-[var(--color-primary-300)]'
			: 'text-xs text-[var(--color-surface-text-muted)]';
	}

	function clearTooltipTimer() {
		if (tooltipTimer !== null) {
			window.clearTimeout(tooltipTimer);
			tooltipTimer = null;
		}
	}

	function hideTooltip() {
		clearTooltipTimer();
		tooltip = null;
	}

	function showTooltip(event: Event, text: string, delay = 300) {
		clearTooltipTimer();
		const target = event.currentTarget;
		if (!(target instanceof HTMLElement)) return;
		tooltipTimer = window.setTimeout(() => {
			const rect = target.getBoundingClientRect();
			tooltip = {
				text,
				top: Math.max(12, Math.min(window.innerHeight - 96, rect.bottom + 8)),
				right: Math.max(12, window.innerWidth - rect.right + 8)
			};
		}, delay);
	}

	function handleResizeMove(event: PointerEvent) {
		if (!isResizing || event.pointerId !== activeResizePointerId) return;
		filterPanelWidth.setTemporary(window.innerWidth - event.clientX);
	}

	function stopResize(event?: PointerEvent) {
		if (!isResizing) return;
		if (event && activeResizePointerId !== null && event.pointerId !== activeResizePointerId) return;

		isResizing = false;
		activeResizePointerId = null;
		window.removeEventListener('pointermove', handleResizeMove);
		window.removeEventListener('pointerup', stopResize);
		window.removeEventListener('pointercancel', stopResize);
		document.documentElement.style.cursor = '';
		document.body.style.userSelect = '';
		filterPanelWidth.set($filterPanelWidth);
	}

	function startResize(event: PointerEvent) {
		if (event.button !== 0) return;

		event.preventDefault();
		event.stopPropagation();
		hideTooltip();
		stopResize();

		isResizing = true;
		activeResizePointerId = event.pointerId;
		filterPanelWidth.setTemporary(window.innerWidth - event.clientX);
		document.documentElement.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		window.addEventListener('pointermove', handleResizeMove);
		window.addEventListener('pointerup', stopResize);
		window.addEventListener('pointercancel', stopResize);
	}

	onMount(() => {
		filterPanelWidth.init();
		if (!wasmExports) {
			void loadBloodWasm().then((exports) => {
				if (exports) {
					wasmExports = exports;
				}
			});
		}
	});

	onDestroy(() => {
		hideTooltip();
		stopResize();
	});
</script>

{#if open && showBackdrop}
	<button
		type="button"
		class="fixed inset-x-0 bottom-0 top-[var(--app-topbar-height)] z-[35] bg-black/70 lg:hidden"
		aria-label="Close filters"
		onclick={onClose}
	></button>
{/if}

<style>
	.filter-panel-shell {
		width: var(--filter-panel-width);
	}

	@media (max-width: 640px) {
		.filter-panel-shell {
			width: min(max(var(--filter-panel-width), 22.5rem), calc(100vw - 0.5rem));
			max-width: calc(100vw - 0.5rem);
		}
	}

	.filter-option-row:not(.filter-option-selected):hover,
	.filter-option-row:not(.filter-option-selected):focus-visible {
		background: color-mix(in srgb, var(--color-surface-text, #e2e8f0) 8%, transparent);
	}
</style>

<div
	class="filter-panel-shell fixed right-0 top-[var(--app-topbar-height)] z-40 h-[calc(100dvh-var(--app-topbar-height))] max-w-[calc(100vw-1rem)] overflow-y-auto border-l border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-xl {open ? 'translate-x-0' : 'invisible translate-x-full pointer-events-none'}"
	style={`--filter-panel-width: ${$filterPanelWidth}px;`}
	aria-hidden={!open}
	inert={!open}
	onscroll={hideTooltip}
>
	<div
		class="group absolute inset-y-0 left-0 z-20 hidden w-3 cursor-col-resize touch-none select-none lg:flex"
		title="Drag to resize filters"
		role="separator"
		aria-orientation="vertical"
		aria-label="Resize filters"
		onpointerdown={startResize}
	>
		<div class="h-full w-px bg-transparent transition-colors group-hover:bg-[var(--color-primary-500)]/55 {isResizing ? 'bg-[var(--color-primary-500)]/70' : ''}"></div>
	</div>
	<div class="sticky top-0 z-10 border-b border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex min-h-12 items-center justify-between gap-2.5 px-3.5 py-2.5">
			<div class="flex items-center gap-1.5">
				<h2 class="text-base font-semibold text-[var(--color-surface-text)]">Filters</h2>
				<button
					type="button"
					onclick={() => showSettings = !showSettings}
					aria-label="Filter settings"
					aria-expanded={showSettings}
					class="inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)] {showSettings ? 'bg-[var(--color-surface-700)] text-[var(--color-surface-text)]' : ''}"
				>
					<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.607 2.296.07 2.572-1.065z"></path>
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z"></path>
					</svg>
					<svg class="h-3 w-3 transition-transform {showSettings ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M19 9l-7 7-7-7"></path>
					</svg>
				</button>
			</div>
			<div class="flex items-center gap-1.5">
				<button
					type="button"
					onclick={onClear}
					disabled={!hasActiveFilters}
					class="rounded px-1.5 py-0.5 text-xs font-semibold text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)] disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-[var(--color-surface-text-muted)]"
				>
					Clear
				</button>
				<button
					onclick={onClose}
					aria-label="Close filters"
					class="rounded p-1 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)]"
				>
					<svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
					</svg>
				</button>
			</div>
		</div>
		{#if showSettings}
			<div class="space-y-2.5 border-t border-[var(--color-surface-border)] px-3.5 pb-3.5 pt-2.5">
				<div>
					<div class="mb-1 text-[11px] font-semibold uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Across categories</div>
					<div class="relative grid grid-cols-3 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-0.5">
						<span
							class="absolute bottom-0.5 left-0.5 top-0.5 rounded-md bg-[var(--color-primary-500)] shadow-sm transition-transform duration-200 ease-out"
							style="width: calc((100% - 0.25rem) / 3); transform: translateX({getModeIndex(filterMode) * 100}%);"
						></span>
						{#each FILTER_MODES as mode}
							<button
								onclick={() => onSetFilterMode(mode)}
								class="relative z-10 rounded-md px-1.5 py-1 text-[11px] font-semibold tracking-wide transition-colors {filterMode === mode ? 'text-white' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
							>
								{mode}
							</button>
						{/each}
					</div>
				</div>
				<div>
					<div class="mb-1 text-[11px] font-semibold uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Within categories</div>
					<div class="relative grid grid-cols-3 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-0.5">
						<span
							class="absolute bottom-0.5 left-0.5 top-0.5 rounded-md bg-[var(--color-primary-500)] shadow-sm transition-transform duration-200 ease-out"
							style="width: calc((100% - 0.25rem) / 3); transform: translateX({getModeIndex(valueFilterMode) * 100}%);"
						></span>
						{#each FILTER_MODES as mode}
							<button
								onclick={() => onSetValueFilterMode(mode)}
								class="relative z-10 rounded-md px-1.5 py-1 text-[11px] font-semibold tracking-wide transition-colors {valueFilterMode === mode ? 'text-white' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
							>
								{mode}
							</button>
						{/each}
					</div>
				</div>
				<div>
					<div class="mb-1 text-[11px] font-semibold uppercase tracking-[0.12em] text-[var(--color-surface-text-muted)]">Filter sort</div>
					<div class="grid grid-cols-2 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-0.5">
						{#each FILTER_OPTION_SORTS as option}
							<button
								type="button"
								onclick={() => filterOptionSort = option.value}
								class="rounded-md px-1.5 py-1 text-xs font-semibold transition-colors {filterOptionSort === option.value ? 'bg-[var(--color-primary-500)] text-white' : 'text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-700)] hover:text-[var(--color-surface-text)]'}"
							>
								{option.label}
							</button>
						{/each}
					</div>
				</div>
			</div>
		{/if}
	</div>

	{#if open}
	<div class="space-y-2 p-3">
		{#if loading && authors.length === 0 && formats.length === 0}
			<p class="px-1 py-1 text-xs text-[var(--color-surface-text-muted)]">Loading filter options…</p>
		{/if}
		<section class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-2.5" aria-labelledby="reading-status-filter-label">
			<div id="reading-status-filter-label" class="mb-1.5 text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Reading Status</div>
			<div class="flex flex-wrap gap-2">
				{#each STATUS_FILTER_OPTIONS as statusOption}
					{@const selected = isStatusSelected(statusOption.value)}
					<button
						type="button"
						onclick={() => onToggleStatus(statusOption.value)}
						aria-pressed={selected}
						class="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs font-semibold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] focus-visible:ring-offset-1 focus-visible:ring-offset-[var(--color-surface-overlay)] {statusChipClass(statusOption.value, selected)}"
					>
						{#if selected}
							<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
								<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path>
							</svg>
						{/if}
						{statusOption.label}
					</button>
				{/each}
			</div>
		</section>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => authorsOpen = !authorsOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-700)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Author</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{authors.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {authorsOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if authorsOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={authorSearch} placeholder="Search authors" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedAuthors as author}
						{@const authorValue = filterOptionValue(author)}
						{@const selected = isAuthorSelected(authorValue) || isAuthorSelected(author.name)}
						<button
							onclick={() => onToggleAuthor(authorValue)}
							onmouseenter={(event) => showTooltip(event, author.name)}
							onfocus={(event) => showTooltip(event, author.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate">{author.name}</span>
							<span class={countClass(selected)}>{author.book_count}</span>
						</button>
					{/each}
					{#if visibleAuthors.length > renderedAuthors.length}
						<button type="button" onclick={() => authorRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedAuthors.length} of {visibleAuthors.length})
						</button>
					{/if}
					{#if authors.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading authors…' : 'No authors found'}</p>
					{:else if visibleAuthors.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching authors</p>
					{/if}
				</div>
			{/if}
		</div>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => seriesOpen = !seriesOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-700)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Series</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{series.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {seriesOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if seriesOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={seriesSearch} placeholder="Search series" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedSeries as serie}
						{@const selected = isSeriesSelected(serie.name)}
						<button
							onclick={() => onToggleSeries(serie.name)}
							onmouseenter={(event) => showTooltip(event, serie.name)}
							onfocus={(event) => showTooltip(event, serie.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate">{serie.name}</span>
							<span class={countClass(selected)}>{serie.book_count}</span>
						</button>
					{/each}
					{#if visibleSeries.length > renderedSeries.length}
						<button type="button" onclick={() => seriesRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedSeries.length} of {visibleSeries.length})
						</button>
					{/if}
					{#if series.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading series…' : 'No series found'}</p>
					{:else if visibleSeries.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching series</p>
					{/if}
				</div>
			{/if}
		</div>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => tagsOpen = !tagsOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-700)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Tags</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{tags.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {tagsOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if tagsOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={tagSearch} placeholder="Search tags" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedTags as tag}
						{@const selected = isTagSelected(tag.name)}
						<button
							onclick={() => onToggleTag(tag.name)}
							onmouseenter={(event) => showTooltip(event, tag.name)}
							onfocus={(event) => showTooltip(event, tag.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate">{tag.name}</span>
							<span class={countClass(selected)}>{tag.book_count}</span>
						</button>
					{/each}
					{#if visibleTags.length > renderedTags.length}
						<button type="button" onclick={() => tagRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedTags.length} of {visibleTags.length})
						</button>
					{/if}
					{#if tags.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading tags…' : 'No tags found'}</p>
					{:else if visibleTags.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching tags</p>
					{/if}
				</div>
			{/if}
		</div>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => formatsOpen = !formatsOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-700)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Format</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{formats.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {formatsOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if formatsOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={formatSearch} placeholder="Search formats" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedFormats as format}
						{@const selected = isFormatSelected(format.name)}
						<button
							onclick={() => onToggleFormat(format.name)}
							onmouseenter={(event) => showTooltip(event, format.name)}
							onfocus={(event) => showTooltip(event, format.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate uppercase tracking-[0.08em]">{format.name}</span>
							<span class={countClass(selected)}>{format.book_count}</span>
						</button>
					{/each}
					{#if visibleFormats.length > renderedFormats.length}
						<button type="button" onclick={() => formatRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedFormats.length} of {visibleFormats.length})
						</button>
					{/if}
					{#if formats.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading formats…' : 'No formats found'}</p>
					{:else if visibleFormats.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching formats</p>
					{/if}
				</div>
			{/if}
		</div>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => publishersOpen = !publishersOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-overlay)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Publisher</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{publishers.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {publishersOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if publishersOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={publisherSearch} placeholder="Search publishers" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedPublishers as publisher}
						{@const selected = isPublisherSelected(publisher.name)}
						<button
							onclick={() => onTogglePublisher(publisher.name)}
							onmouseenter={(event) => showTooltip(event, publisher.name)}
							onfocus={(event) => showTooltip(event, publisher.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate">{publisher.name}</span>
							<span class={countClass(selected)}>{publisher.book_count}</span>
						</button>
					{/each}
					{#if visiblePublishers.length > renderedPublishers.length}
						<button type="button" onclick={() => publisherRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedPublishers.length} of {visiblePublishers.length})
						</button>
					{/if}
					{#if publishers.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading publishers…' : 'No publishers found'}</p>
					{:else if visiblePublishers.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching publishers</p>
					{/if}
				</div>
			{/if}
		</div>

		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)]">
			<button onclick={() => languagesOpen = !languagesOpen} class="flex w-full items-center justify-between border-l-4 border-[var(--color-primary-500)]/50 bg-[var(--color-surface-base)] px-3 py-2 transition-colors hover:bg-[var(--color-surface-overlay)]">
				<span class="text-[11px] font-bold uppercase tracking-[0.14em] text-[var(--color-surface-text)]">Language</span>
				<div class="flex items-center space-x-2">
					<span class="rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">{languages.length}</span>
					<svg class="h-4 w-4 text-[var(--color-surface-text-muted)] transition-transform {languagesOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
					</svg>
				</div>
			</button>
			{#if languagesOpen}
				<div class="border-b border-[var(--color-surface-border)] p-2">
					<input type="search" bind:value={languageSearch} placeholder="Search languages" class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none" />
				</div>
				<div class="max-h-48 overflow-y-auto">
					{#each renderedLanguages as language}
						{@const selected = isLanguageSelected(language.name)}
						<button
							onclick={() => onToggleLanguage(language.name)}
							onmouseenter={(event) => showTooltip(event, language.name)}
							onfocus={(event) => showTooltip(event, language.name, 0)}
							onmouseleave={hideTooltip}
							onblur={hideTooltip}
							class={filterRowClass(selected, 'grid-cols-[1rem_minmax(0,1fr)_auto]')}
						>
							<span class="flex h-4 w-4 items-center justify-center">
								{#if selected}
									<svg class="h-4 w-4 text-[var(--color-primary-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
									</svg>
								{/if}
							</span>
							<span class="min-w-0 truncate">{language.name}</span>
							<span class={countClass(selected)}>{language.book_count}</span>
						</button>
					{/each}
					{#if visibleLanguages.length > renderedLanguages.length}
						<button type="button" onclick={() => languageRenderLimit += OPTION_RENDER_STEP} class="w-full border-t border-[var(--color-surface-border)] px-3 py-2 text-center text-xs font-medium text-[var(--color-primary-300)] hover:bg-[var(--color-surface-700)]/60">
							Show more ({renderedLanguages.length} of {visibleLanguages.length})
						</button>
					{/if}
					{#if languages.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">{loading ? 'Loading languages…' : 'No languages found'}</p>
					{:else if visibleLanguages.length === 0}
						<p class="px-3 py-2 text-sm text-[var(--color-surface-text-muted)]">No matching languages</p>
					{/if}
				</div>
			{/if}
		</div>
	</div>
	{/if}
</div>

{#if tooltip}
	<div
		class="pointer-events-none fixed z-[70] max-w-[min(28rem,calc(100vw-2rem))] rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-sm leading-snug text-[var(--color-surface-text)] shadow-2xl"
		style={`top: ${tooltip.top}px; right: ${tooltip.right}px;`}
		role="tooltip"
	>
		{tooltip.text}
	</div>
{/if}
