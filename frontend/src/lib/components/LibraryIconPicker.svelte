<script lang="ts">
	import {
		ALL_LIBRARY_ICONS,
		ICON_PACK_LABELS,
		PRIME_LIBRARY_ICONS,
		SPRITE_ICON_PACKS,
		getIconsForSource,
		isSpriteIconSource,
		parseLibraryIcon,
		sanitizeSvgMarkup,
		searchLibraryIcons,
		serializeCustomLibraryIcon,
		serializePngLibraryIcon,
		type BuiltinIconSource,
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

	const PAGE_SIZE = 88;

	let activeTab = $state<IconTab>('all');
	let searchQuery = $state('');
	let page = $state(0);

	const selected = $derived(parseLibraryIcon(selectedIcon));

	const activeSourceIcons = $derived.by((): LibraryIconDefinition[] => {
		if (activeTab === 'all') return ALL_LIBRARY_ICONS;
		return getIconsForSource(activeTab);
	});

	const filteredIcons = $derived(searchLibraryIcons(activeSourceIcons, searchQuery));
	const totalPages = $derived(Math.max(1, Math.ceil(filteredIcons.length / PAGE_SIZE)));
	const currentPage = $derived(Math.min(page, totalPages - 1));
	const visibleIcons = $derived(
		filteredIcons.slice(currentPage * PAGE_SIZE, (currentPage + 1) * PAGE_SIZE)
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

	$effect(() => {
		if (!open) return;
		const current = parseLibraryIcon(selectedIcon);
		searchQuery = '';
		if (current && isSpriteIconSource(current.source)) {
			activeTab = current.source;
			const packIcons = getIconsForSource(current.source);
			const index = packIcons.findIndex((icon) => icon.value === current.value);
			page = Math.max(0, Math.floor(index / PAGE_SIZE));
		} else if (current?.source === 'svg' || current?.source === 'custom' || current?.source === 'image') {
			activeTab = 'svg';
			page = 0;
		} else if (current?.source === 'prime' && current.svg) {
			activeTab = 'prime';
			page = 0;
		} else {
			activeTab = 'all';
			page = 0;
		}
		showCustomEditor = current?.source === 'custom' || current?.source === 'image';
		populateCustomEditor(current);
	});
</script>

{#if open}
	<div
		class="fixed inset-0 z-[130] flex items-center justify-center bg-black/70 p-4"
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

		<div class="relative z-10 flex max-h-[90vh] w-full max-w-6xl flex-col overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
			<header class="flex items-center justify-between gap-4 border-b border-[var(--color-surface-border)] px-6 py-4">
				<div class="flex items-center gap-3">
					<div class="flex h-10 w-10 items-center justify-center rounded-md bg-[var(--color-primary-500)]/20 text-[var(--color-primary-400)]">
						<svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
							<path d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 0 0 2.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 0 0 1.066 2.573c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 0 0-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 0 0-2.573 1.066c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 0 0-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 0 0-1.066-2.573c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 0 0 1.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.573-1.066z" />
							<path d="M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0z" />
						</svg>
					</div>
					<div>
						<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">Choose an icon</h2>
						<p class="text-sm text-[var(--color-surface-text-muted)]">Search across all icon sets, browse individual libraries, or add your own SVG or PNG</p>
					</div>
				</div>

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
			</header>

			<div class="flex min-h-0 flex-1 flex-col overflow-hidden">
				<div class="border-b border-[var(--color-surface-border)] px-4 sm:px-6">
					<div class="flex gap-1 overflow-x-auto" role="tablist" aria-label="Icon libraries">
						<button
							type="button"
							role="tab"
							aria-selected={activeTab === 'all'}
							onclick={() => selectTab('all')}
							class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-3 text-sm font-medium transition-colors {activeTab === 'all' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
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
							class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-3 text-sm font-medium transition-colors {activeTab === 'prime' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
						>
							Prime
							<span class="text-[11px] opacity-65">{PRIME_LIBRARY_ICONS.length}</span>
						</button>
						<button
							type="button"
							role="tab"
							aria-selected={activeTab === 'svg'}
							onclick={() => selectTab('svg')}
							class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-3 text-sm font-medium transition-colors {activeTab === 'svg' ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
						>
							SVG & PNG
						</button>
						{#each SPRITE_ICON_PACKS as pack (pack.id)}
							<button
								type="button"
								role="tab"
								aria-selected={activeTab === pack.id}
								onclick={() => selectTab(pack.id)}
								class="library-icon-tab inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap px-3.5 py-3 text-sm font-medium transition-colors {activeTab === pack.id ? 'active text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
							>
								{pack.label}
								<span class="text-[11px] opacity-65">{pack.icons.length.toLocaleString()}</span>
							</button>
						{/each}
					</div>
				</div>

				<div class="min-h-0 flex-1 overflow-y-auto px-4 py-4 sm:px-6">
					<div class="space-y-4">
						<div class="flex flex-wrap items-center justify-between gap-3">
							<div class="relative min-w-[240px] flex-1 max-w-xl">
								<svg class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--color-surface-text-muted)]" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<circle cx="11" cy="11" r="7"></circle>
									<path d="m20 20-3.5-3.5"></path>
								</svg>
								<input
									type="search"
									bind:value={searchQuery}
									oninput={() => (page = 0)}
									aria-label={searchPlaceholder}
									placeholder={searchPlaceholder}
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] py-2 pl-10 pr-3 text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
								/>
							</div>

							{#if filteredIcons.length > PAGE_SIZE || activeTab === 'all' || isSpriteIconSource(activeTab)}
								<div class="flex flex-wrap items-center gap-3 text-sm text-[var(--color-surface-text-muted)]">
									<span aria-live="polite">
										{filteredIcons.length.toLocaleString()} {filteredIcons.length === 1 ? 'icon' : 'icons'}
										{#if totalPages > 1}
											· Page {currentPage + 1} of {totalPages}
										{/if}
									</span>
									{#if totalPages > 1}
										<div class="flex gap-2">
											<button
												type="button"
												disabled={currentPage === 0}
												onclick={() => (page = currentPage - 1)}
												class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm hover:bg-[var(--color-surface-base)] disabled:opacity-40"
											>
												Previous
											</button>
											<button
												type="button"
												disabled={currentPage >= totalPages - 1}
												onclick={() => (page = currentPage + 1)}
												class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm hover:bg-[var(--color-surface-base)] disabled:opacity-40"
											>
												Next
											</button>
										</div>
									{/if}
								</div>
							{/if}
						</div>

						{#if activeTab === 'svg'}
							<div class="flex flex-wrap items-center gap-2">
								<button
									type="button"
									onclick={openCustomEditor}
									class="inline-flex items-center gap-2 rounded-md border border-dashed border-[var(--color-surface-border)] px-3 py-2 text-sm text-[var(--color-primary-400)] hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)]"
								>
									<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
										<path d="M12 5v14"></path>
										<path d="M5 12h14"></path>
									</svg>
									Add custom
								</button>
								{#if selected?.source === 'custom' || selected?.source === 'image'}
									<span class="text-xs text-[var(--color-surface-text-muted)]">Custom icon saved with the library.</span>
								{/if}
							</div>

							{#if showCustomEditor}
								<div class="space-y-4 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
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
						{/if}

						<div class="grid grid-cols-[repeat(auto-fill,minmax(92px,1fr))] gap-3">
							{#each visibleIcons as icon (icon.value)}
								<button
									type="button"
									onclick={() => chooseIcon(icon.value)}
									aria-pressed={isSelected(icon.value)}
									class="flex min-h-[96px] flex-col items-center justify-center gap-1.5 rounded-lg border p-2.5 text-center transition-colors {isSelected(icon.value) ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10 text-[var(--color-primary-400)]' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-overlay)]'}"
									title={activeTab === 'all' ? `${icon.label} (${ICON_PACK_LABELS[icon.source]})` : icon.label}
								>
									<div class="library-icon-picker-svg flex h-8 w-8 shrink-0 items-center justify-center">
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
								<p class="col-span-full py-6 text-center text-sm text-[var(--color-surface-text-muted)]">No matching icons.</p>
							{/each}
						</div>

						{#if totalPages > 1}
							<div class="flex items-center justify-end gap-2 pt-2">
								<button
									type="button"
									disabled={currentPage === 0}
									onclick={() => (page = currentPage - 1)}
									class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:opacity-40"
								>
									Previous
								</button>
								<span class="text-xs text-[var(--color-surface-text-muted)]">
									Page {currentPage + 1} of {totalPages}
								</span>
								<button
									type="button"
									disabled={currentPage >= totalPages - 1}
									onclick={() => (page = currentPage + 1)}
									class="rounded-md border border-[var(--color-surface-border)] px-3 py-1.5 text-sm text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:opacity-40"
								>
									Next
								</button>
							</div>
						{/if}
					</div>
				</div>
			</div>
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
