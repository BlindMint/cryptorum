<script lang="ts">
	import { untrack } from 'svelte';
	import {
		ALL_LIBRARY_ICONS,
		ICON_GRID_GAP,
		ICON_PACK_LABELS,
		ICON_TILE_HEIGHT,
		PRIME_LIBRARY_ICONS,
		SPRITE_ICON_PACKS,
		calculateIconGridLayout,
		getIconsForSource,
		isSpriteIconSource,
		parseLibraryIcon,
		sanitizeSvgMarkup,
		searchLibraryIcons,
		serializeCustomLibraryIcon,
		serializePngLibraryIcon,
		type BuiltinIconSource,
		type IconGridLayout,
		type LibraryIconDefinition,
		type ParsedLibraryIcon
	} from '$lib/utils/library-icons';
	import { defaultSvgThemeColor, themeSvgMarkup, readPngIcon } from '$lib/utils/custom-icons';

	type IconTab = 'all' | BuiltinIconSource;

	interface Props {
		open: boolean;
		selectedIcon?: string;
		onSelect?: (value: string) => void;
		onClose?: () => void;
	}

	let {
		open = false,
		selectedIcon = '',
		onSelect,
		onClose
	}: Props = $props();

	let activeTab = $state<IconTab>('all');
	let searchQuery = $state('');
	let page = $state(0);
	let gridContainerEl = $state<HTMLDivElement | null>(null);
	let searchInputEl = $state<HTMLInputElement | null>(null);
	let gridLayout = $state<IconGridLayout>(calculateIconGridLayout(1000, 480));
	let wasOpen = false;

	const selected = $derived(parseLibraryIcon(selectedIcon));

	const selectedSourceLabel = $derived.by(() => {
		if (!selected) return '';
		if (selected.source === 'custom') return 'Custom SVG';
		if (selected.source === 'image') return 'PNG';
		return ICON_PACK_LABELS[selected.source];
	});

	const activeSourceIcons = $derived.by((): LibraryIconDefinition[] => {
		if (activeTab === 'all') return ALL_LIBRARY_ICONS;
		return getIconsForSource(activeTab);
	});

	const filteredIcons = $derived(searchLibraryIcons(activeSourceIcons, searchQuery));
	const pageSize = $derived(gridLayout.pageSize);
	const totalPages = $derived(Math.max(1, Math.ceil(filteredIcons.length / pageSize)));
	const currentPage = $derived(Math.min(page, totalPages - 1));
	const visibleIcons = $derived(
		filteredIcons.slice(currentPage * pageSize, (currentPage + 1) * pageSize)
	);

	const searchPlaceholder = $derived.by(() => {
		if (activeTab === 'all') {
			return `Search all ${ALL_LIBRARY_ICONS.length.toLocaleString()} icons across every library`;
		}
		if (activeTab === 'prime') return 'Search Prime Icons';
		if (activeTab === 'svg') return 'Search SVG Library';
		return `Search ${ICON_PACK_LABELS[activeTab]} icons`;
	});

	let showCustomEditor = $state(false);
	let customName = $state('');
	let customSvg = $state('');
	let customFormat = $state<'svg' | 'png'>('svg');
	let customUseThemeColor = $state<boolean | null>(null);
	let customPng = $state('');
	let pngLoading = $state(false);
	let pngError = $state('');
	let pngLoadToken = 0;

	const effectiveThemeColor = $derived(customUseThemeColor ?? defaultSvgThemeColor(customSvg));
	const customPreview = $derived(
		customFormat === 'png'
			? customPng
				? (parseLibraryIcon(serializePngLibraryIcon(customName || 'PNG', customPng))?.svg ?? '')
				: ''
			: effectiveThemeColor
				? themeSvgMarkup(sanitizeSvgMarkup(customSvg))
				: sanitizeSvgMarkup(customSvg)
	);

	const isCustomEditorVisible = $derived(activeTab === 'svg' && showCustomEditor);

	function populateCustomEditor(current: ParsedLibraryIcon | null) {
		pngLoadToken++;
		pngLoading = false;
		pngError = '';
		customName = current?.source === 'custom' || current?.source === 'image' ? current.name : '';
		customSvg = current?.source === 'custom' ? (current.rawSvg ?? current.svg) : '';
		customUseThemeColor = current?.source === 'custom' ? (current.useThemeColor ?? null) : null;
		customFormat = current?.source === 'image' ? 'png' : 'svg';
		customPng = current?.imageDataUrl ?? '';
	}

	async function uploadPng(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		const token = ++pngLoadToken;
		pngLoading = true;
		pngError = '';
		try {
			const dataUrl = await readPngIcon(file);
			if (token !== pngLoadToken) return;
			customPng = dataUrl;
			if (!customName.trim()) customName = file.name.replace(/\.png$/i, '');
		} catch (error) {
			if (token === pngLoadToken) {
				pngError = error instanceof Error ? error.message : 'Could not load this PNG.';
			}
		} finally {
			if (token === pngLoadToken) pngLoading = false;
			input.value = '';
		}
	}

	function selectTab(tab: IconTab) {
		activeTab = tab;
		page = 0;
		if (tab !== 'svg') {
			showCustomEditor = false;
		}
	}

	function jumpToCurrentIcon() {
		if (!selected) return;
		searchQuery = '';
		if (selected.source === 'custom' || selected.source === 'image') {
			activeTab = 'svg';
			page = 0;
			showCustomEditor = true;
			populateCustomEditor(selected);
			return;
		}
		if (selected.source === 'prime' || selected.source === 'svg' || isSpriteIconSource(selected.source)) {
			activeTab = selected.source;
			showCustomEditor = false;
			const packIcons = getIconsForSource(selected.source);
			const index = packIcons.findIndex((icon) => icon.value === selected.value);
			page = index >= 0 ? Math.floor(index / pageSize) : 0;
		}
	}

	function closePicker() {
		onClose?.();
	}

	function chooseIcon(value: string) {
		onSelect?.(value);
		onClose?.();
	}

	function isSelected(value: string): boolean {
		return selected?.value === value;
	}

	function addCustomIcon() {
		const name = customName.trim();
		if (!name || pngLoading) return;
		if (customFormat === 'png') {
			if (customPng) chooseIcon(serializePngLibraryIcon(name, customPng));
		} else {
			const svg = sanitizeSvgMarkup(customSvg);
			if (!/<svg\b/i.test(svg)) return;
			chooseIcon(serializeCustomLibraryIcon(name, svg, effectiveThemeColor));
		}
	}

	function openCustomEditor() {
		showCustomEditor = true;
		populateCustomEditor(parseLibraryIcon(selectedIcon));
	}

	// Always open on the "All" tab with a clean search state, and focus search on desktop.
	$effect(() => {
		if (!open) {
			wasOpen = false;
			return;
		}
		if (wasOpen) return;
		wasOpen = true;

		const current = untrack(() => parseLibraryIcon(selectedIcon));
		activeTab = 'all';
		searchQuery = '';
		page = 0;
		showCustomEditor = false;
		populateCustomEditor(current);

		if (
			typeof window !== 'undefined' &&
			typeof window.matchMedia === 'function' &&
			window.matchMedia('(pointer: fine)').matches
		) {
			requestAnimationFrame(() => {
				searchInputEl?.focus();
			});
		}
	});

	// Dynamically compute cols × rows from the live grid viewport box so full pages fill
	// complete rows without scrolling and preserve approximate position across window resizes.
	$effect(() => {
		if (!open || !gridContainerEl || isCustomEditorVisible) return;
		const el = gridContainerEl;

		const updateLayout = (width: number, height: number) => {
			if (width <= 0 || height <= 0) return;
			const next = calculateIconGridLayout(width, height);
			const prev = untrack(() => gridLayout);
			if (
				next.cols === prev.cols &&
				next.rows === prev.rows &&
				next.needsScrollFallback === prev.needsScrollFallback
			) {
				return;
			}
			const firstIndex = untrack(() => Math.min(page, Math.max(0, Math.ceil(filteredIcons.length / prev.pageSize) - 1))) * prev.pageSize;
			gridLayout = next;
			if (firstIndex > 0) {
				page = Math.floor(firstIndex / next.pageSize);
			}
		};

		const rect = el.getBoundingClientRect();
		updateLayout(rect.width, rect.height);

		if (typeof ResizeObserver === 'undefined') return;
		const observer = new ResizeObserver((entries) => {
			const entry = entries[0];
			if (!entry) return;
			updateLayout(entry.contentRect.width, entry.contentRect.height);
		});
		observer.observe(el);
		return () => observer.disconnect();
	});
</script>

{#if open}
	<div
		class="fixed inset-0 z-[130] flex items-center justify-center bg-black/70 p-3 sm:p-4"
		role="dialog"
		aria-modal="true"
		tabindex="0"
		onkeydown={(e) => {
			if (e.key === 'Escape') closePicker();
		}}
	>
		<button
			type="button"
			class="absolute inset-0"
			aria-label="Close icon picker"
			onclick={closePicker}
		></button>

		<div class="relative z-10 flex h-[min(88vh,820px)] w-full max-w-6xl flex-col overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
			<header class="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-4 py-3.5 sm:px-6">
				<div class="flex min-w-0 items-center gap-3">
					<div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-[var(--color-primary-500)]/20 text-[var(--color-primary-400)]">
						<svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 0 0 2.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 0 0 1.066 2.573c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 0 0-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 0 0-2.573 1.066c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 0 0-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 0 0-1.066-2.573c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 0 0 1.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.573-1.066z" />
							<path d="M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0z" />
						</svg>
					</div>
					<div class="min-w-0">
						<h2 class="truncate text-base font-semibold text-[var(--color-surface-text)] sm:text-lg">Choose an icon</h2>
						<p class="hidden truncate text-xs text-[var(--color-surface-text-muted)] sm:block">Search across all icon sets, browse individual libraries, or add your own SVG or PNG</p>
					</div>
				</div>

				<div class="flex shrink-0 items-center gap-2">
					{#if selected?.svg}
						<button
							type="button"
							onclick={jumpToCurrentIcon}
							title={selected.source === 'custom' || selected.source === 'image'
								? `Edit current ${selectedSourceLabel.toLowerCase()} icon`
								: `Show current icon in ${selectedSourceLabel}`}
							class="inline-flex max-w-[200px] items-center gap-2 rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 text-left text-xs text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] sm:max-w-[260px]"
						>
							<span class="library-icon-picker-svg flex h-4 w-4 shrink-0 items-center justify-center text-[var(--color-primary-400)]">
								{@html selected.svg}
							</span>
							<span class="min-w-0 truncate">
								<span class="font-medium">{selected.label}</span>
								<span class="hidden text-[var(--color-surface-text-muted)] sm:inline"> · {selectedSourceLabel}</span>
							</span>
							{#if selected.source === 'custom' || selected.source === 'image'}
								<span class="shrink-0 rounded bg-[var(--color-primary-500)]/15 px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-primary-400)]">Edit</span>
							{/if}
						</button>
					{/if}

					<button
						type="button"
						class="inline-flex h-9 w-9 items-center justify-center rounded-md text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
						aria-label="Close"
						onclick={closePicker}
					>
						<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M18 6 6 18"></path>
							<path d="m6 6 12 12"></path>
						</svg>
					</button>
				</div>
			</header>

			<div class="shrink-0 border-b border-[var(--color-surface-border)] px-4 sm:px-6">
				<div class="flex gap-1 overflow-x-auto" role="tablist" aria-label="Icon libraries">
					<button
						type="button"
						role="tab"
						aria-selected={activeTab === 'all'}
						onclick={() => selectTab('all')}
						class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-2.5 text-sm font-medium transition-colors {activeTab === 'all' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
					>
						<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<circle cx="11" cy="11" r="7"></circle>
							<path d="m20 20-3.5-3.5"></path>
						</svg>
						All
					</button>
					<button
						type="button"
						role="tab"
						aria-selected={activeTab === 'prime'}
						onclick={() => selectTab('prime')}
						class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-2.5 text-sm font-medium transition-colors {activeTab === 'prime' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
					>
						Prime
						<span class="text-[11px] opacity-65">{PRIME_LIBRARY_ICONS.length}</span>
					</button>
					<button
						type="button"
						role="tab"
						aria-selected={activeTab === 'svg'}
						onclick={() => selectTab('svg')}
						class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-2.5 text-sm font-medium transition-colors {activeTab === 'svg' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
					>
						SVG & PNG
					</button>
					{#each SPRITE_ICON_PACKS as pack (pack.id)}
						<button
							type="button"
							role="tab"
							aria-selected={activeTab === pack.id}
							onclick={() => selectTab(pack.id)}
							class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-2.5 text-sm font-medium transition-colors {activeTab === pack.id ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
						>
							{pack.label}
							<span class="text-[11px] opacity-65">{pack.icons.length.toLocaleString()}</span>
						</button>
					{/each}
				</div>
			</div>

			<div class="shrink-0 border-b border-[var(--color-surface-border)]/60 px-4 py-3 sm:px-6">
				<div class="flex flex-wrap items-center justify-between gap-3">
					<div class="relative min-w-[220px] max-w-xl flex-1">
						<svg class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--color-surface-text-muted)]" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<circle cx="11" cy="11" r="7"></circle>
							<path d="m20 20-3.5-3.5"></path>
						</svg>
						<input
							bind:this={searchInputEl}
							type="search"
							bind:value={searchQuery}
							oninput={() => (page = 0)}
							aria-label={searchPlaceholder}
							placeholder={searchPlaceholder}
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] py-2 pl-10 pr-3 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
						/>
					</div>

					{#if activeTab === 'svg'}
						<div class="flex items-center gap-2">
							<button
								type="button"
								onclick={() => (showCustomEditor ? (showCustomEditor = false) : openCustomEditor())}
								class="inline-flex items-center gap-2 rounded-md border border-dashed border-[var(--color-surface-border)] px-3 py-1.5 text-sm text-[var(--color-primary-400)] hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)]"
							>
								<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									{#if showCustomEditor}
										<path d="M18 6 6 18"></path>
										<path d="m6 6 12 12"></path>
									{:else}
										<path d="M12 5v14"></path>
										<path d="M5 12h14"></path>
									{/if}
								</svg>
								{showCustomEditor ? 'Hide custom editor' : 'Add custom'}
							</button>
						</div>
					{/if}
				</div>
			</div>

			<div
				class="min-h-0 flex-1 px-4 py-3 sm:px-6 {isCustomEditorVisible || gridLayout.needsScrollFallback ? 'overflow-y-auto' : 'overflow-hidden'}"
			>
				{#if isCustomEditorVisible}
					<div class="mb-4 space-y-4 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
						<div class="flex gap-2" role="group" aria-label="Custom icon format">
							<button type="button" aria-pressed={customFormat === 'svg'} onclick={() => (customFormat = 'svg')} class="format-choice">SVG</button>
							<button type="button" aria-pressed={customFormat === 'png'} onclick={() => (customFormat = 'png')} class="format-choice">PNG</button>
						</div>
						<div class="grid gap-4 sm:grid-cols-2">
							<div>
								<label class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]" for="custom-icon-name">Icon name</label>
								<input
									id="custom-icon-name"
									type="text"
									bind:value={customName}
									placeholder="e.g. my-library-icon"
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
								/>
							</div>
							<div>
								{#if customFormat === 'svg'}
									<label class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]" for="custom-icon-svg">SVG markup</label>
									<textarea
										id="custom-icon-svg"
										bind:value={customSvg}
										rows="6"
										placeholder="<svg ...>...</svg>"
										class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 font-mono text-xs text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
									></textarea>
									<label class="mt-3 flex items-center gap-2 text-sm text-[var(--color-surface-text)]">
										<input
											type="checkbox"
											checked={effectiveThemeColor}
											onchange={(event) => (customUseThemeColor = event.currentTarget.checked)}
										/>
										Use theme color
									</label>
									<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">Matches the icon color to your theme. Transparent areas stay transparent.</p>
								{:else}
									<label class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]" for="custom-icon-png">PNG image</label>
									<input
										id="custom-icon-png"
										type="file"
										accept="image/png,.png"
										onchange={uploadPng}
										class="w-full text-sm text-[var(--color-surface-text)]"
									/>
									<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">PNG colors and transparency are preserved. Transparent backgrounds work best.</p>
									{#if pngLoading}<p role="status" class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Preparing image…</p>{/if}
									{#if pngError}<p role="alert" class="mt-2 text-xs text-red-400">{pngError}</p>{/if}
								{/if}
							</div>
						</div>

						<div class="flex items-center gap-3">
							<button
								type="button"
								onclick={addCustomIcon}
								disabled={!customName.trim() || !customPreview || pngLoading}
								class="accent-action inline-flex items-center gap-2 rounded-md px-3 py-2 text-sm font-medium transition-colors"
							>
								<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M12 5v14"></path>
									<path d="M5 12h14"></path>
								</svg>
								Add and select
							</button>
							<button
								type="button"
								onclick={() => (showCustomEditor = false)}
								class="inline-flex items-center gap-2 rounded-md border border-[var(--color-surface-border)] px-3 py-2 text-sm text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
							>
								Close
							</button>
						</div>

						{#if customPreview}
							<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-3">
								<div class="mb-2 text-xs uppercase tracking-wide text-[var(--color-surface-text-muted)]">Preview</div>
								<div class="flex items-center gap-3">
									<div class="library-icon-picker-svg flex h-10 w-10 items-center justify-center text-[var(--color-primary-400)]">
										{@html customPreview}
									</div>
									<div>
										<div class="text-sm font-medium text-[var(--color-surface-text)]">{customName}</div>
										<div class="text-xs text-[var(--color-surface-text-muted)]">{customFormat === 'png' ? 'PNG image' : 'Custom SVG'}</div>
									</div>
								</div>
							</div>
						{/if}
					</div>
				{/if}

				<div
					bind:this={gridContainerEl}
					class={isCustomEditorVisible ? 'w-full' : 'h-full w-full'}
				>
					<div
						class="grid content-start"
						style="grid-template-columns: repeat({gridLayout.cols}, minmax(0, 1fr)); gap: {ICON_GRID_GAP}px;"
					>
						{#each visibleIcons as icon (icon.value)}
							<button
								type="button"
								onclick={() => chooseIcon(icon.value)}
								aria-pressed={isSelected(icon.value)}
								style="height: {ICON_TILE_HEIGHT}px;"
								class="flex flex-col items-center justify-center gap-1.5 overflow-hidden rounded-lg border px-2 py-2 text-center transition-colors {isSelected(icon.value) ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10 text-[var(--color-primary-400)]' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-overlay)]'}"
								title={activeTab === 'all' ? `${icon.label} (${ICON_PACK_LABELS[icon.source]})` : icon.label}
							>
								<div class="library-icon-picker-svg flex h-7 w-7 shrink-0 items-center justify-center">
									{@html icon.svg}
								</div>
								<div class="line-clamp-2 w-full text-[11px] leading-tight">{icon.label}</div>
								{#if activeTab === 'all'}
									<span class="max-w-full truncate rounded bg-[var(--color-surface-overlay)] px-1.5 py-0.5 text-[9px] font-medium leading-none text-[var(--color-surface-text-muted)]">
										{ICON_PACK_LABELS[icon.source]}
									</span>
								{/if}
							</button>
						{:else}
							<p class="col-span-full py-10 text-center text-sm text-[var(--color-surface-text-muted)]">No matching icons.</p>
						{/each}
					</div>
				</div>
			</div>

			<footer class="flex shrink-0 items-center justify-between gap-3 border-t border-[var(--color-surface-border)] px-4 py-3 sm:px-6">
				<span class="text-xs text-[var(--color-surface-text-muted)] sm:text-sm" aria-live="polite">
					{filteredIcons.length.toLocaleString()} {filteredIcons.length === 1 ? 'icon' : 'icons'}
					· Page {currentPage + 1} of {totalPages}
				</span>

				<div class="flex items-center gap-1.5 sm:gap-2">
					<button
						type="button"
						disabled={currentPage === 0}
						onclick={() => (page = 0)}
						aria-label="First page"
						title="First page"
						class="hidden rounded-md border border-[var(--color-surface-border)] px-2.5 py-1.5 text-sm text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:opacity-40 sm:inline-flex"
					>
						&laquo;
					</button>
					<button
						type="button"
						disabled={currentPage === 0}
						onclick={() => (page = currentPage - 1)}
						class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] hover:bg-[var(--color-surface-base)] disabled:opacity-40"
					>
						Previous
					</button>
					<button
						type="button"
						disabled={currentPage >= totalPages - 1}
						onclick={() => (page = currentPage + 1)}
						class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] hover:bg-[var(--color-surface-base)] disabled:opacity-40"
					>
						Next
					</button>
					<button
						type="button"
						disabled={currentPage >= totalPages - 1}
						onclick={() => (page = totalPages - 1)}
						aria-label="Last page"
						title="Last page"
						class="hidden rounded-md border border-[var(--color-surface-border)] px-2.5 py-1.5 text-sm text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:opacity-40 sm:inline-flex"
					>
						&raquo;
					</button>
				</div>
			</footer>
		</div>
	</div>
{/if}

<style>
	.format-choice {
		border: 1px solid var(--color-surface-border);
		border-radius: 6px;
		padding: 6px 14px;
		font-size: 14px;
		color: var(--color-surface-text);
	}
	.format-choice[aria-pressed='true'] {
		border-color: var(--color-primary-500);
		background: color-mix(in srgb, var(--color-primary-500) 12%, transparent);
	}
	.format-choice:focus-visible {
		outline: 2px solid var(--color-primary-500);
		outline-offset: 2px;
	}
	:global(.library-icon-picker-svg svg) {
		display: block;
		width: 100%;
		height: 100%;
		overflow: visible;
	}

	.library-icon-tab {
		position: relative;
	}

	.library-icon-tab::after {
		content: '';
		position: absolute;
		left: 0.75rem;
		right: 0.75rem;
		bottom: 0;
		height: 2px;
		border-radius: 999px;
		background: var(--color-primary-500);
		opacity: 0;
		transform: scaleX(0.35);
		transition: opacity 140ms ease-out, transform 160ms ease-out;
	}

	.library-icon-tab.active::after {
		opacity: 1;
		transform: scaleX(1);
	}
</style>
