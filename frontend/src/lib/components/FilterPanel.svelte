<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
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
	type MetadataCategoryId = 'authors' | 'series' | 'tags' | 'publishers' | 'languages';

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

	const PREFS_STORAGE_KEY = 'cryptorumFilterPanelPrefs';
	const FILTER_MODE_OPTIONS = [
		{ id: 'AND', name: 'AND' },
		{ id: 'OR', name: 'OR' },
		{ id: 'NOT', name: 'NOT' }
	] as const;
	const FILTER_SORT_OPTIONS = [
		{ id: 'alpha', name: 'A–Z' },
		{ id: 'count', name: 'Count' }
	] as const;
	const STATUS_FILTER_OPTIONS: StatusFilterOption[] = [
		{ value: 'unread', label: 'Unread' },
		{ value: 'reading', label: 'Reading' },
		{ value: 'finished', label: 'Finished' }
	];
	const PREVIEW_LIMIT = 10;
	const SEARCH_PREVIEW_LIMIT = 40;
	const INLINE_EXPAND_STEP = 50;
	const FOCUSED_RENDER_STEP = 100;
	const SEARCH_THRESHOLD = 8;

	const filterOptionCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

	let showSettings = $state(false);
	let wasmExports = $state<BloodWasmExports | null>(getLoadedBloodWasm());
	let filterOptionSort = $state<FilterOptionSort>('alpha');
	let focusedCategory = $state<MetadataCategoryId | null>(null);
	let focusedRenderLimit = $state(FOCUSED_RENDER_STEP);
	let openSections = $state<Record<MetadataCategoryId, boolean>>({
		authors: true,
		series: true,
		tags: true,
		publishers: false,
		languages: false
	});
	let searchQueries = $state<Record<MetadataCategoryId, string>>({
		authors: '',
		series: '',
		tags: '',
		publishers: '',
		languages: ''
	});
	let renderLimits = $state<Record<MetadataCategoryId, number>>({
		authors: PREVIEW_LIMIT,
		series: PREVIEW_LIMIT,
		tags: PREVIEW_LIMIT,
		publishers: PREVIEW_LIMIT,
		languages: PREVIEW_LIMIT
	});

	let scrollContainer = $state<HTMLDivElement | null>(null);
	let focusedSentinel = $state<HTMLDivElement | null>(null);
	let isResizing = $state(false);
	let activeResizePointerId: number | null = null;
	let tooltip = $state<{ text: string; top: number; right: number } | null>(null);
	let tooltipTimer: number | null = null;
	let prefsLoaded = false;

	function persistPrefs() {
		if (!prefsLoaded || typeof window === 'undefined') return;
		try {
			localStorage.setItem(
				PREFS_STORAGE_KEY,
				JSON.stringify({
					sort: filterOptionSort,
					openSections
				})
			);
		} catch {
			// Ignore storage errors in restricted environments.
		}
	}

	function loadPrefs() {
		if (typeof window === 'undefined') return;
		try {
			const raw = localStorage.getItem(PREFS_STORAGE_KEY);
			if (raw) {
				const parsed = JSON.parse(raw);
				if (parsed?.sort === 'alpha' || parsed?.sort === 'count') {
					filterOptionSort = parsed.sort;
				}
				if (parsed?.openSections && typeof parsed.openSections === 'object') {
					openSections = {
						authors: typeof parsed.openSections.authors === 'boolean' ? parsed.openSections.authors : true,
						series: typeof parsed.openSections.series === 'boolean' ? parsed.openSections.series : true,
						tags: typeof parsed.openSections.tags === 'boolean' ? parsed.openSections.tags : true,
						publishers: typeof parsed.openSections.publishers === 'boolean' ? parsed.openSections.publishers : false,
						languages: typeof parsed.openSections.languages === 'boolean' ? parsed.openSections.languages : false
					};
				}
			}
		} catch {
			// Ignore invalid stored preferences.
		} finally {
			prefsLoaded = true;
		}
	}

	function setFilterSort(sort: FilterOptionSort) {
		filterOptionSort = sort;
		persistPrefs();
	}

	function toggleSection(id: MetadataCategoryId) {
		openSections = { ...openSections, [id]: !openSections[id] };
		persistPrefs();
	}

	function openFocusedCategory(id: MetadataCategoryId) {
		focusedCategory = id;
		focusedRenderLimit = FOCUSED_RENDER_STEP;
		hideTooltip();
		if (scrollContainer) {
			scrollContainer.scrollTop = 0;
		}
	}

	function closeFocusedCategory() {
		focusedCategory = null;
		hideTooltip();
		if (scrollContainer) {
			scrollContainer.scrollTop = 0;
		}
	}

	function updateCategorySearch(id: MetadataCategoryId, value: string) {
		searchQueries = { ...searchQueries, [id]: value };
		renderLimits = {
			...renderLimits,
			[id]: value.trim() ? SEARCH_PREVIEW_LIMIT : PREVIEW_LIMIT
		};
		if (focusedCategory === id) {
			focusedRenderLimit = FOCUSED_RENDER_STEP;
		}
	}

	function expandCategoryLimit(id: MetadataCategoryId) {
		renderLimits = {
			...renderLimits,
			[id]: renderLimits[id] + INLINE_EXPAND_STEP
		};
	}

	function collapseCategoryLimit(id: MetadataCategoryId) {
		renderLimits = {
			...renderLimits,
			[id]: searchQueries[id].trim() ? SEARCH_PREVIEW_LIMIT : PREVIEW_LIMIT
		};
	}

	function filterOptionValue(option: FilterOption): string {
		return option.value || option.name;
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

	function computeVisibleOptions(
		options: FilterOption[],
		query: string,
		sort: FilterOptionSort,
		isSelected: (option: FilterOption) => boolean,
		pinSelected: boolean
	): FilterOption[] {
		const trimmed = query.trim();
		let filtered: FilterOption[];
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

		const sorted = sortedFilterOptions(filtered, sort);
		if (!pinSelected) return sorted;
		// In compact overview mode, pin selected options at the top so active choices stay visible.
		const selectedItems: FilterOption[] = [];
		const unselectedItems: FilterOption[] = [];
		for (const item of sorted) {
			if (isSelected(item)) {
				selectedItems.push(item);
			} else {
				unselectedItems.push(item);
			}
		}
		return selectedItems.length > 0 ? [...selectedItems, ...unselectedItems] : sorted;
	}

	type CategoryConfig = {
		id: MetadataCategoryId;
		label: string;
		placeholder: string;
		emptyLabel: string;
		noMatchLabel: string;
		options: FilterOption[];
		isSelected: (option: FilterOption) => boolean;
		onToggle: (option: FilterOption) => void;
	};

	const categories = $derived<CategoryConfig[]>([
		{
			id: 'authors',
			label: 'Author',
			placeholder: 'Search authors…',
			emptyLabel: 'No authors found',
			noMatchLabel: 'No matching authors',
			options: authors,
			isSelected: (option) => isAuthorSelected(filterOptionValue(option)) || isAuthorSelected(option.name),
			onToggle: (option) => onToggleAuthor(filterOptionValue(option))
		},
		{
			id: 'series',
			label: 'Series',
			placeholder: 'Search series…',
			emptyLabel: 'No series found',
			noMatchLabel: 'No matching series',
			options: series,
			isSelected: (option) => isSeriesSelected(option.name),
			onToggle: (option) => onToggleSeries(option.name)
		},
		{
			id: 'tags',
			label: 'Tags',
			placeholder: 'Search tags…',
			emptyLabel: 'No tags found',
			noMatchLabel: 'No matching tags',
			options: tags,
			isSelected: (option) => isTagSelected(option.name),
			onToggle: (option) => onToggleTag(option.name)
		},
		{
			id: 'publishers',
			label: 'Publisher',
			placeholder: 'Search publishers…',
			emptyLabel: 'No publishers found',
			noMatchLabel: 'No matching publishers',
			options: publishers,
			isSelected: (option) => isPublisherSelected(option.name),
			onToggle: (option) => onTogglePublisher(option.name)
		},
		{
			id: 'languages',
			label: 'Language',
			placeholder: 'Search languages…',
			emptyLabel: 'No languages found',
			noMatchLabel: 'No matching languages',
			options: languages,
			isSelected: (option) => isLanguageSelected(option.name),
			onToggle: (option) => onToggleLanguage(option.name)
		}
	]);

	const sortedFormats = $derived(open ? sortedFilterOptions(formats, filterOptionSort) : []);

	const visibleByCategory = $derived.by(() => {
		const map = {} as Record<MetadataCategoryId, FilterOption[]>;
		for (const cat of categories) {
			const shouldCompute = open && (focusedCategory === cat.id || (focusedCategory === null && openSections[cat.id]));
			map[cat.id] = shouldCompute
				? computeVisibleOptions(cat.options, searchQueries[cat.id], filterOptionSort, cat.isSelected, focusedCategory !== cat.id)
				: [];
		}
		return map;
	});

	const selectedCountByCategory = $derived.by(() => {
		const counts = {} as Record<MetadataCategoryId, number>;
		for (const cat of categories) {
			let n = 0;
			for (const opt of cat.options) {
				if (cat.isSelected(opt)) n++;
			}
			counts[cat.id] = n;
		}
		return counts;
	});

	type ActiveChip = {
		key: string;
		category: string;
		label: string;
		onRemove: () => void;
	};

	const activeChips = $derived.by(() => {
		if (!open || !hasActiveFilters) return [] as ActiveChip[];
		const chips: ActiveChip[] = [];
		for (const st of STATUS_FILTER_OPTIONS) {
			if (isStatusSelected(st.value)) {
				chips.push({
					key: `status:${st.value}`,
					category: 'Status',
					label: st.label,
					onRemove: () => onToggleStatus(st.value)
				});
			}
		}
		for (const fmt of formats) {
			if (isFormatSelected(fmt.name)) {
				chips.push({
					key: `format:${fmt.name}`,
					category: 'Format',
					label: fmt.name.toUpperCase(),
					onRemove: () => onToggleFormat(fmt.name)
				});
			}
		}
		for (const cat of categories) {
			for (const opt of cat.options) {
				if (cat.isSelected(opt)) {
					chips.push({
						key: `${cat.id}:${filterOptionValue(opt)}`,
						category: cat.label,
						label: opt.name,
						onRemove: () => cat.onToggle(opt)
					});
				}
			}
		}
		return chips;
	});

	const selectedStatusCount = $derived(
		STATUS_FILTER_OPTIONS.filter((st) => isStatusSelected(st.value)).length
	);
	const selectedFormatCount = $derived(
		formats.filter((fmt) => isFormatSelected(fmt.name)).length
	);

	const focusedConfig = $derived(
		focusedCategory ? categories.find((c) => c.id === focusedCategory) ?? null : null
	);

	// Auto-load additional items while scrolling in Focused ("Browse all") mode.
	$effect(() => {
		if (!open || !focusedCategory || !focusedSentinel || !scrollContainer) return;
		const total = visibleByCategory[focusedCategory]?.length ?? 0;
		if (focusedRenderLimit >= total) return;

		const observer = new IntersectionObserver(
			(entries) => {
				if (entries.some((entry) => entry.isIntersecting)) {
					focusedRenderLimit += FOCUSED_RENDER_STEP;
				}
			},
			{ root: scrollContainer, rootMargin: '240px 0px' }
		);
		observer.observe(focusedSentinel);
		return () => observer.disconnect();
	});

	$effect(() => {
		if (!open && focusedCategory) {
			focusedCategory = null;
		}
	});

	function statusChipClass(value: string, selected: boolean): string {
		if (!selected) {
			return 'border-[var(--color-surface-border)] bg-transparent text-[var(--color-surface-text-muted)] hover:border-[var(--color-primary-500)]/60 hover:bg-[var(--color-primary-500)]/6 hover:text-[var(--color-surface-text)]';
		}
		if (value === 'reading') {
			return 'border-blue-500/60 bg-blue-500/18 text-blue-200 hover:bg-blue-500/26';
		}
		if (value === 'finished') {
			return 'border-emerald-500/60 bg-emerald-500/18 text-emerald-200 hover:bg-emerald-500/26';
		}
		return 'border-[var(--color-primary-500)]/65 bg-[var(--color-primary-500)]/16 text-[var(--color-primary-300)] hover:bg-[var(--color-primary-500)]/24';
	}

	function formatChipClass(selected: boolean): string {
		if (selected) {
			return 'border-[var(--color-primary-500)]/70 bg-[var(--color-primary-500)]/16 text-[var(--color-primary-300)] hover:bg-[var(--color-primary-500)]/24';
		}
		return 'border-[var(--color-surface-border)] bg-transparent text-[var(--color-surface-text)] hover:border-[var(--color-primary-500)]/55 hover:bg-[var(--color-primary-500)]/6';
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

	function showTruncatedTooltip(event: Event, text: string, delay = 320) {
		clearTooltipTimer();
		const target = event.currentTarget;
		if (!(target instanceof HTMLElement)) return;
		const labelEl = target.querySelector<HTMLElement>('[data-filter-label]');
		// Only show tooltip when the label is actually truncated.
		if (labelEl && labelEl.scrollWidth <= labelEl.clientWidth + 1) {
			tooltip = null;
			return;
		}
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

	function handleKeydown(event: KeyboardEvent) {
		if (!open) return;
		if (event.key === 'Escape' && focusedCategory) {
			event.preventDefault();
			closeFocusedCategory();
		}
	}

	onMount(() => {
		filterPanelWidth.init();
		loadPrefs();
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

<svelte:window onkeydown={handleKeydown} />

{#if open && showBackdrop}
	<button
		type="button"
		class="fixed inset-x-0 bottom-0 top-[var(--app-topbar-height)] z-[35] bg-black/70 lg:hidden"
		aria-label="Close filters"
		onclick={onClose}
	></button>
{/if}

{#snippet categoryIcon(kind: 'status' | 'format' | MetadataCategoryId, active = false)}
	{@const iconClass = `h-[15px] w-[15px] flex-shrink-0 transition-colors ${active ? 'text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] group-hover/header:text-[var(--color-surface-text)]'}`}
	{#if kind === 'status'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"></path>
		</svg>
	{:else if kind === 'format'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M7 21h10a2 2 0 002-2V9.414a1 1 0 00-.293-.707l-5.414-5.414A1 1 0 0012.586 3H7a2 2 0 00-2 2v14a2 2 0 002 2z"></path>
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M13 3v5a1 1 0 001 1h5"></path>
		</svg>
	{:else if kind === 'authors'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z"></path>
		</svg>
	{:else if kind === 'series'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 012-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10"></path>
		</svg>
	{:else if kind === 'tags'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M7 7h.01M7 3h5c.512 0 1.024.195 1.414.586l7 7a2 2 0 010 2.828l-7 7a2 2 0 01-2.828 0l-7-7A1.994 1.994 0 013 12V7a4 4 0 014-4z"></path>
		</svg>
	{:else if kind === 'publishers'}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M19 21V5a2 2 0 00-2-2H7a2 2 0 00-2 2v16m14 0h2m-2 0h-5m-9 0H3m2 0h5M9 7h1m-1 4h1m4-4h1m-1 4h1m-5 10v-5a1 1 0 011-1h2a1 1 0 011 1v5m-4 0h4"></path>
		</svg>
	{:else}
		<svg class={iconClass} fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
			<path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.9" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9m-9 9a9 9 0 019-9"></path>
		</svg>
	{/if}
{/snippet}

{#snippet optionRow(cat: CategoryConfig, option: FilterOption)}
	{@const selected = cat.isSelected(option)}
	<li class="reader-list-row" class:active={selected}>
		<button
			type="button"
			onclick={() => cat.onToggle(option)}
			onmouseenter={(event) => showTruncatedTooltip(event, option.name)}
			onfocus={(event) => showTruncatedTooltip(event, option.name, 0)}
			onmouseleave={hideTooltip}
			onblur={hideTooltip}
			class="filter-option-btn"
		>
			<span class="filter-check" aria-hidden="true">
				{#if selected}
					<svg class="h-3.5 w-3.5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path>
					</svg>
				{/if}
			</span>
			<span
				data-filter-label
				class="reader-list-row-content min-w-0 flex-1 truncate {selected ? 'font-medium text-[var(--color-primary-300)]' : 'text-[var(--color-surface-text)]'}"
			>
				{option.name}
			</span>
			<span class="flex-shrink-0 text-xs tabular-nums {selected ? 'font-semibold text-[var(--color-primary-300)]' : 'text-[var(--color-surface-text-muted)]'}">
				{option.book_count ?? 0}
			</span>
		</button>
	</li>
{/snippet}

<aside
	class="filter-panel-shell fixed right-0 top-[var(--app-topbar-height)] z-40 flex h-[calc(100dvh-var(--app-topbar-height))] max-w-[calc(100vw-1rem)] flex-col overflow-hidden border-l border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-xl transition-transform duration-200 ease-out {open ? 'translate-x-0' : 'translate-x-full pointer-events-none'}"
	style={`--filter-panel-width: ${$filterPanelWidth}px;`}
	aria-label="Filters"
	aria-hidden={!open}
	inert={!open}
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

	<!-- Pinned Top Header -->
	<div class="flex-shrink-0 border-b border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex min-h-12 items-center justify-between gap-2 px-3.5 py-2">
			<div class="flex min-w-0 items-center gap-1.5">
				{#if focusedConfig}
					<button
						type="button"
						onclick={closeFocusedCategory}
						class="inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
						aria-label="Back to all filters"
					>
						<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"></path>
						</svg>
						<span>Filters</span>
					</button>
					<span class="text-[var(--color-surface-border)]">/</span>
					{@render categoryIcon(focusedConfig.id, selectedCountByCategory[focusedConfig.id] > 0)}
					<h2 class="truncate text-sm font-semibold text-[var(--color-surface-text)]">{focusedConfig.label}</h2>
					<span class="text-xs tabular-nums text-[var(--color-surface-text-muted)]">({focusedConfig.options.length.toLocaleString()})</span>
				{:else}
					<h2 class="text-sm font-semibold text-[var(--color-surface-text)]">Filters</h2>
					<button
						type="button"
						onclick={() => showSettings = !showSettings}
						aria-label="Filter settings"
						aria-expanded={showSettings}
						title="Filter matching & sort options"
						class="inline-flex items-center gap-0.5 rounded-md px-1.5 py-1 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] {showSettings ? 'bg-[var(--color-surface-base)] text-[var(--color-primary-300)]' : ''}"
					>
						<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.607 2.296.07 2.572-1.065z"></path>
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z"></path>
						</svg>
						<svg class="h-3 w-3 transition-transform {showSettings ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M19 9l-7 7-7-7"></path>
						</svg>
					</button>
				{/if}
			</div>
			<div class="flex flex-shrink-0 items-center gap-1">
				<button
					type="button"
					onclick={onClear}
					disabled={!hasActiveFilters}
					class="rounded-md px-2 py-1 text-xs font-medium text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-[var(--color-surface-text-muted)]"
				>
					Clear
				</button>
				<button
					type="button"
					onclick={onClose}
					aria-label="Close filters"
					class="rounded-md p-1 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
				>
					<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
					</svg>
				</button>
			</div>
		</div>

		{#if showSettings && !focusedConfig}
			<div class="space-y-3 border-t border-[var(--color-surface-border)] bg-[var(--color-surface-base)]/40 px-3.5 py-3">
				<div>
					<div class="reader-section-title mb-1.5">Across categories</div>
					<ChoiceChips
						label="Match across categories"
						columns={3}
						value={filterMode}
						options={FILTER_MODE_OPTIONS}
						onchange={(value) => onSetFilterMode(value as FilterMode)}
					/>
				</div>
				<div>
					<div class="reader-section-title mb-1.5">Within categories</div>
					<ChoiceChips
						label="Match within categories"
						columns={3}
						value={valueFilterMode}
						options={FILTER_MODE_OPTIONS}
						onchange={(value) => onSetValueFilterMode(value as FilterMode)}
					/>
				</div>
				<div>
					<div class="reader-section-title mb-1.5">Option sort</div>
					<ChoiceChips
						label="Filter option sort"
						columns={2}
						value={filterOptionSort}
						options={FILTER_SORT_OPTIONS}
						onchange={(value) => setFilterSort(value as FilterOptionSort)}
					/>
				</div>
			</div>
		{/if}

		<!-- Pinned search bar when browsing a single category in Focus mode -->
		{#if focusedConfig}
			<div class="border-t border-[var(--color-surface-border)] px-3.5 py-2.5">
				<input
					type="search"
					value={searchQueries[focusedConfig.id]}
					oninput={(e) => updateCategorySearch(focusedConfig.id, e.currentTarget.value)}
					placeholder={focusedConfig.placeholder}
					class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none"
				/>
			</div>
		{/if}
	</div>

	<!-- Single Unified Scroll Container (zero nested scroll traps) -->
	{#if open}
		<div
			bind:this={scrollContainer}
			class="min-h-0 flex-1 overflow-y-auto overscroll-contain pb-[calc(24px+env(safe-area-inset-bottom))]"
			onscroll={hideTooltip}
		>
			{#if focusedConfig}
				{@const visible = visibleByCategory[focusedConfig.id]}
				{@const rendered = visible.slice(0, focusedRenderLimit)}
				{#if focusedConfig.options.length === 0}
					<p class="px-4 py-6 text-center text-sm text-[var(--color-surface-text-muted)]">
						{loading ? `Loading ${focusedConfig.label.toLowerCase()}…` : focusedConfig.emptyLabel}
					</p>
				{:else if visible.length === 0}
					<p class="px-4 py-6 text-center text-sm text-[var(--color-surface-text-muted)]">{focusedConfig.noMatchLabel}</p>
				{:else}
					<ul class="reader-list">
						{#each rendered as option (`${focusedConfig.id}:${filterOptionValue(option)}`)}
							{@render optionRow(focusedConfig, option)}
						{/each}
					</ul>
					{#if visible.length > rendered.length}
						<div bind:this={focusedSentinel} class="border-t border-[var(--color-surface-border)]/60 px-3.5 py-2.5 text-center">
							<button
								type="button"
								onclick={() => focusedRenderLimit += FOCUSED_RENDER_STEP}
								class="text-xs font-medium text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]"
							>
								Show more ({rendered.length.toLocaleString()} of {visible.length.toLocaleString()})
							</button>
						</div>
					{/if}
				{/if}
			{:else}
				<div class="divide-y divide-[var(--color-surface-border)]">
					{#if loading && authors.length === 0 && formats.length === 0}
						<p class="px-3.5 py-2.5 text-xs text-[var(--color-surface-text-muted)]">Loading filter options…</p>
					{/if}

					<!-- Active Filters Summary Strip -->
					{#if activeChips.length > 0}
						<section class="bg-[var(--color-surface-base)]/40 px-3.5 py-2.5" aria-label="Active filters">
							<div class="mb-1.5 flex items-center justify-between gap-2">
								<span class="reader-section-title">Active ({activeChips.length})</span>
								<button
									type="button"
									onclick={onClear}
									class="text-[11px] font-medium text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]"
								>
									Clear all
								</button>
							</div>
							<div class="flex flex-wrap gap-1.5">
								{#each activeChips as chip (chip.key)}
									<button
										type="button"
										onclick={chip.onRemove}
										title={`Remove ${chip.category}: ${chip.label}`}
										class="inline-flex max-w-full items-center gap-1 rounded-full border border-[var(--color-primary-500)]/50 bg-[var(--color-primary-500)]/14 px-2 py-0.5 text-xs text-[var(--color-primary-300)] transition-colors hover:bg-[var(--color-primary-500)]/24"
									>
										<span class="truncate">{chip.label}</span>
										<span class="flex-shrink-0 text-[11px] opacity-80" aria-hidden="true">×</span>
									</button>
								{/each}
							</div>
						</section>
					{/if}

					<!-- Reading Status (compact chips) -->
					<section aria-labelledby="reading-status-filter-label">
						<div class="filter-section-header is-open">
							<div class="flex min-w-0 items-center gap-2">
								{@render categoryIcon('status', selectedStatusCount > 0)}
								<span id="reading-status-filter-label" class="truncate">Reading Status</span>
								{#if selectedStatusCount > 0}
									<span class="rounded-full bg-[var(--color-primary-500)]/18 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-[var(--color-primary-300)]">
										{selectedStatusCount}
									</span>
								{/if}
							</div>
						</div>
						<div class="flex flex-wrap gap-1.5 px-3.5 py-2.5">
							{#each STATUS_FILTER_OPTIONS as statusOption}
								{@const selected = isStatusSelected(statusOption.value)}
								<button
									type="button"
									onclick={() => onToggleStatus(statusOption.value)}
									aria-pressed={selected}
									class="inline-flex items-center gap-1 rounded-full border px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] {statusChipClass(statusOption.value, selected)}"
								>
									{#if selected}
										<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path>
										</svg>
									{/if}
									{statusOption.label}
								</button>
							{/each}
						</div>
					</section>

					<!-- Format (compact chips — no search box or scroll box needed) -->
					<section aria-labelledby="format-filter-label">
						<div class="filter-section-header is-open">
							<div class="flex min-w-0 items-center gap-2">
								{@render categoryIcon('format', selectedFormatCount > 0)}
								<span id="format-filter-label" class="truncate">Format</span>
								{#if selectedFormatCount > 0}
									<span class="rounded-full bg-[var(--color-primary-500)]/18 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-[var(--color-primary-300)]">
										{selectedFormatCount}
									</span>
								{/if}
							</div>
							<span class="text-xs font-normal tabular-nums text-[var(--color-surface-text-muted)]">{formats.length}</span>
						</div>
						<div class="px-3.5 py-2.5">
							{#if sortedFormats.length === 0}
								<p class="text-xs text-[var(--color-surface-text-muted)]">{loading ? 'Loading formats…' : 'No formats found'}</p>
							{:else}
								<div class="flex flex-wrap gap-1.5">
									{#each sortedFormats as format (format.name)}
										{@const selected = isFormatSelected(format.name)}
										<button
											type="button"
											onclick={() => onToggleFormat(format.name)}
											aria-pressed={selected}
											class="inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-primary-500)] {formatChipClass(selected)}"
										>
											<span class="uppercase tracking-[0.06em]">{format.name}</span>
											<span class="text-[11px] tabular-nums opacity-75">{format.book_count ?? 0}</span>
										</button>
									{/each}
								</div>
							{/if}
						</div>
					</section>

					<!-- Flat Single-Scroll Metadata Accordions -->
					{#each categories as cat (cat.id)}
						{@const isOpen = openSections[cat.id]}
						{@const visible = visibleByCategory[cat.id]}
						{@const limit = renderLimits[cat.id]}
						{@const rendered = visible.slice(0, limit)}
						{@const selectedCount = selectedCountByCategory[cat.id]}
						{@const hasQuery = searchQueries[cat.id].trim().length > 0}
						{@const showSearch = cat.options.length > SEARCH_THRESHOLD || hasQuery}
						<section aria-label={cat.label}>
							<button
								type="button"
								onclick={() => toggleSection(cat.id)}
								aria-expanded={isOpen}
								class="filter-section-header filter-section-header-btn group/header {isOpen ? 'is-open is-sticky' : ''}"
							>
								<div class="flex min-w-0 items-center gap-2">
									{@render categoryIcon(cat.id, selectedCount > 0)}
									<span class="truncate">{cat.label}</span>
									{#if selectedCount > 0}
										<span class="rounded-full bg-[var(--color-primary-500)]/18 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-[var(--color-primary-300)]">
											{selectedCount}
										</span>
									{/if}
								</div>
								<div class="flex flex-shrink-0 items-center gap-2">
									<span class="text-xs font-normal tabular-nums text-[var(--color-surface-text-muted)]">{cat.options.length.toLocaleString()}</span>
									<svg class="h-3.5 w-3.5 text-[var(--color-surface-text-muted)] transition-transform group-hover/header:text-[var(--color-surface-text)] {isOpen ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"></path>
									</svg>
								</div>
							</button>

							{#if isOpen}
								{#if showSearch}
									<div class="px-3.5 py-2">
										<input
											type="search"
											value={searchQueries[cat.id]}
											oninput={(e) => updateCategorySearch(cat.id, e.currentTarget.value)}
											placeholder={cat.placeholder}
											class="h-8 w-full rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 text-xs text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:border-[var(--color-primary-500)] focus:outline-none"
										/>
									</div>
								{/if}

								{#if cat.options.length === 0}
									<p class="px-3.5 py-3 text-xs text-[var(--color-surface-text-muted)]">{loading ? `Loading ${cat.label.toLowerCase()}…` : cat.emptyLabel}</p>
								{:else if visible.length === 0}
									<p class="px-3.5 py-3 text-xs text-[var(--color-surface-text-muted)]">{cat.noMatchLabel}</p>
								{:else}
									<ul class="reader-list {showSearch ? 'border-t border-[var(--color-surface-border)]/45' : ''}">
										{#each rendered as option (`${cat.id}:${filterOptionValue(option)}`)}
											{@render optionRow(cat, option)}
										{/each}
									</ul>

									{#if visible.length > rendered.length || limit > (hasQuery ? SEARCH_PREVIEW_LIMIT : PREVIEW_LIMIT)}
										<div class="flex items-center justify-between gap-2 border-t border-[var(--color-surface-border)]/45 bg-[var(--color-surface-base)]/25 px-3.5 py-2 text-xs">
											<div class="flex items-center gap-3">
												{#if visible.length > rendered.length}
													<button
														type="button"
														onclick={() => expandCategoryLimit(cat.id)}
														class="font-medium text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]"
													>
														+{Math.min(INLINE_EXPAND_STEP, visible.length - rendered.length)} more
													</button>
												{/if}
												{#if limit > (hasQuery ? SEARCH_PREVIEW_LIMIT : PREVIEW_LIMIT)}
													<button
														type="button"
														onclick={() => collapseCategoryLimit(cat.id)}
														class="text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]"
													>
														Show less
													</button>
												{/if}
											</div>
											{#if visible.length > PREVIEW_LIMIT}
												<button
													type="button"
													onclick={() => openFocusedCategory(cat.id)}
													class="inline-flex items-center gap-1 font-medium text-[var(--color-surface-text-muted)] hover:text-[var(--color-primary-300)]"
													title={`Browse all ${visible.length.toLocaleString()} ${cat.label.toLowerCase()} options`}
												>
													<span>Browse all ({visible.length.toLocaleString()})</span>
													<svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
														<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"></path>
													</svg>
												</button>
											{/if}
										</div>
									{/if}
								{/if}
							{/if}
						</section>
					{/each}
				</div>
			{/if}
		</div>
	{/if}
</aside>

{#if tooltip}
	<div
		class="pointer-events-none fixed z-[70] max-w-[min(28rem,calc(100vw-2rem))] rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-xs leading-snug text-[var(--color-surface-text)] shadow-2xl"
		style={`top: ${tooltip.top}px; right: ${tooltip.right}px;`}
		role="tooltip"
	>
		{tooltip.text}
	</div>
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

	.filter-section-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		width: 100%;
		padding: 9px 14px;
		background: color-mix(in srgb, var(--color-surface-text) 5.5%, var(--color-surface-base));
		color: var(--color-surface-text);
		font-size: 13.5px;
		font-weight: 600;
		line-height: 1.25;
		letter-spacing: 0.005em;
		text-align: left;
		transition: background-color 140ms ease;
	}

	.filter-section-header.is-open {
		border-bottom: 1px solid color-mix(in srgb, var(--color-surface-border) 80%, transparent);
	}

	.filter-section-header.is-sticky {
		position: sticky;
		top: 0;
		z-index: 10;
	}

	.filter-section-header-btn {
		cursor: pointer;
	}

	.filter-section-header-btn:hover {
		background: color-mix(in srgb, var(--color-surface-text) 9.5%, var(--color-surface-base));
	}

	.filter-section-header-btn:focus-visible {
		outline: 2px solid var(--color-primary-500);
		outline-offset: -2px;
	}

	.filter-option-btn {
		display: flex;
		align-items: center;
		gap: 8px;
		width: 100%;
		padding: 7px 14px;
		border: 0;
		background: transparent;
		text-align: left;
		font-size: 13px;
		line-height: 1.35;
		cursor: pointer;
	}

	.filter-option-btn:focus-visible {
		outline: 2px solid var(--color-primary-500);
		outline-offset: -2px;
	}

	.filter-check {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 14px;
		height: 14px;
		flex-shrink: 0;
	}

	@media (prefers-reduced-motion: reduce) {
		.filter-panel-shell {
			transition: none;
		}
	}
</style>
