<script lang="ts">
	import { onDestroy } from 'svelte';
	import ComicReadingOptions from '$lib/components/ComicReadingOptions.svelte';
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
	import ThemePreviewSwatch from '$lib/components/ThemePreviewSwatch.svelte';
	import CustomThemeEditor from '$lib/components/CustomThemeEditor.svelte';
	import {
		readerSettings,
		epubThemes,
		fontFamilies,
		fontWeightOptions,
		cbxFitModes,
		cbxScrollModes,
		skipIntervalOptions
	} from '$lib/stores/readerSettings';
	import {
		currentTheme,
		addCustomTheme,
		updateCustomTheme,
		removeCustomTheme,
		generateId,
		type CustomTheme
	} from '$lib/stores/theme';

	type ReaderSectionId = 'general' | 'epub' | 'pdf' | 'cbx' | 'speed' | 'audio';

	const readerSections: Array<{ id: ReaderSectionId; label: string }> = [
		{ id: 'general', label: 'General' },
		{ id: 'epub', label: 'eBook' },
		{ id: 'pdf', label: 'PDF' },
		{ id: 'cbx', label: 'Comics' },
		{ id: 'speed', label: 'Speed' },
		{ id: 'audio', label: 'Audio' }
	];

	const pdfViewModeOptions = [
		{ id: 'light', name: 'Light' },
		{ id: 'dark', name: 'Dark' },
		{ id: 'inverted', name: 'Extra Dark' },
		{ id: 'sepia', name: 'Sepia' }
	];

	const pdfOpeningFitOptions = [
		{ id: 'fit-page', name: 'Fit page' },
		{ id: 'fit-width', name: 'Fit width' }
	];

	let activeSection = $state<ReaderSectionId>('general');
	let autoSaved = $state(false);
	let autoSavedTimer: number | null = null;
	let showCustomThemeEditor = $state(false);
	let editingCustomTheme = $state<CustomTheme | null>(null);

	function markAutoSaved() {
		autoSaved = true;
		if (autoSavedTimer !== null) {
			window.clearTimeout(autoSavedTimer);
		}
		autoSavedTimer = window.setTimeout(() => {
			autoSaved = false;
			autoSavedTimer = null;
		}, 1800);
	}

	function updateWakeSetting(key: 'keepScreenOnWhileReading' | 'keepScreenOnWhileAppOpen', value: boolean) {
		readerSettings.update((current) => ({ ...current, [key]: value }));
		markAutoSaved();
	}

	function updateReaderClock(enabled: boolean) {
		readerSettings.update((current) => ({ ...current, showReaderClock: enabled }));
		markAutoSaved();
	}

	function updateShowCurrentSection(enabled: boolean) {
		readerSettings.update((current) => ({ ...current, showCurrentSection: enabled }));
		markAutoSaved();
	}

	function updateReaderThemeSetting(theme: string) {
		readerSettings.updateReaderTheme(theme);
		markAutoSaved();
	}

	function updateEpubSetting(key: string, value: any) {
		readerSettings.updateEpub({ [key]: value });
		markAutoSaved();
	}

	function updatePdfSetting(key: string, value: any) {
		readerSettings.updatePdf({ [key]: value });
		markAutoSaved();
	}

	function updateCbxSetting(key: string, value: any) {
		readerSettings.updateCbx({
			[key]: value,
			...(key === 'fitMode' && value === 'fit-width' ? { stripMaxWidthPercent: 100 } : {}),
			...(key === 'stripMaxWidthPercent' ? { fitMode: 'fit-width' as const } : {}),
			mangaMode: false
		});
		markAutoSaved();
	}

	function updateAudioSetting(key: string, value: any) {
		readerSettings.updateAudio({ [key]: value });
		markAutoSaved();
	}

	function updateSpeedReaderSetting(key: string, value: any) {
		readerSettings.updateSpeedReader({ [key]: value });
		markAutoSaved();
	}

	function openAddCustomTheme() {
		editingCustomTheme = null;
		showCustomThemeEditor = true;
	}

	function openEditCustomTheme(theme: CustomTheme) {
		editingCustomTheme = theme;
		showCustomThemeEditor = true;
	}

	function handleSaveCustomTheme(saved: { id?: string; name: string; foreground: string; background: string }) {
		if (saved.id) {
			updateCustomTheme(saved.id, {
				name: saved.name,
				foreground: saved.foreground,
				background: saved.background
			});
		} else {
			const id = generateId();
			addCustomTheme({
				id,
				name: saved.name,
				foreground: saved.foreground,
				background: saved.background
			});
			updateReaderThemeSetting(id);
		}
		showCustomThemeEditor = false;
		editingCustomTheme = null;
	}

	onDestroy(() => {
		if (autoSavedTimer !== null) {
			window.clearTimeout(autoSavedTimer);
			autoSavedTimer = null;
		}
		void readerSettings.flushPendingSave(true);
	});
</script>

<div class="space-y-5">
	<!-- Reader Sub-navigation -->
	<div class="flex flex-wrap items-center justify-between gap-3">
		<div class="flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Reader settings sections">
			{#each readerSections as section}
				<button
					type="button"
					role="tab"
					aria-selected={activeSection === section.id}
					onclick={() => (activeSection = section.id)}
					class="rounded-lg border px-3 py-1.5 text-sm font-medium transition-colors {activeSection === section.id
						? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/15 text-[var(--color-primary-300)]'
						: 'border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] text-[var(--color-surface-text-muted)] hover:border-[var(--color-surface-500)] hover:text-[var(--color-surface-text)]'}"
				>
					{section.label}
				</button>
			{/each}
		</div>
		<div class="flex items-center gap-1.5 text-xs" aria-live="polite">
			{#if autoSaved}
				<span class="inline-flex items-center gap-1 rounded-full border border-[var(--color-primary-500)]/30 bg-[var(--color-primary-500)]/10 px-2.5 py-1 font-medium text-[var(--color-primary-300)]">
					<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
					</svg>
					<span>Saved</span>
				</span>
			{:else}
				<span class="text-[var(--color-surface-text-muted)]">Changes save automatically</span>
			{/if}
		</div>
	</div>

	{#if activeSection === 'general'}
		<!-- General Reader Preferences -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9.75 17L9 20l-1 1h8l-1-1-.75-3M3 13h18M5 17h14a2 2 0 002-2V5a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">General Reader Preferences</h2>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Shared screen wake and reader chrome options.</p>
				</div>
			</div>
			<div class="divide-y divide-[var(--color-surface-border)] px-5">
				<label for="keep-screen-reading" class="flex items-center justify-between gap-4 py-3.5">
					<span>
						<span class="block text-sm font-medium text-[var(--color-surface-text)]">Keep screen on while reading</span>
						<span class="mt-0.5 block text-xs leading-5 text-[var(--color-surface-text-muted)]">Applies to eBook, PDF, comics, audio, and speed reader.</span>
					</span>
					<input id="keep-screen-reading" type="checkbox" checked={$readerSettings.keepScreenOnWhileReading} onchange={(e) => updateWakeSetting('keepScreenOnWhileReading', e.currentTarget.checked)} class="settings-switch" />
				</label>
				<label for="keep-screen-app" class="flex items-center justify-between gap-4 py-3.5">
					<span>
						<span class="block text-sm font-medium text-[var(--color-surface-text)]">Keep screen on while app is open</span>
						<span class="mt-0.5 block text-xs leading-5 text-[var(--color-surface-text-muted)]">Applies across library, settings, search, book details, and readers.</span>
					</span>
					<input id="keep-screen-app" type="checkbox" checked={$readerSettings.keepScreenOnWhileAppOpen} onchange={(e) => updateWakeSetting('keepScreenOnWhileAppOpen', e.currentTarget.checked)} class="settings-switch" />
				</label>
				<label for="show-reader-clock" class="flex items-center justify-between gap-4 py-3.5">
					<span>
						<span class="block text-sm font-medium text-[var(--color-surface-text)]">Show Clock in Readers</span>
						<span class="mt-0.5 block text-xs leading-5 text-[var(--color-surface-text-muted)]">Display the current time in the reader header bar.</span>
					</span>
					<input type="checkbox" id="show-reader-clock" checked={$readerSettings.showReaderClock ?? false} onchange={(e) => updateReaderClock(e.currentTarget.checked)} class="settings-switch" />
				</label>
				<label for="show-current-section" class="flex items-center justify-between gap-4 py-3.5">
					<span>
						<span class="block text-sm font-medium text-[var(--color-surface-text)]">Show Current Section</span>
						<span class="mt-0.5 block text-xs leading-5 text-[var(--color-surface-text-muted)]">Display the active chapter or section title while reading.</span>
					</span>
					<input type="checkbox" id="show-current-section" checked={$readerSettings.showCurrentSection} onchange={(e) => updateShowCurrentSection(e.currentTarget.checked)} class="settings-switch" />
				</label>
			</div>
		</div>

		<!-- Shared Reader Theme -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 21a4 4 0 01-4-4V5a2 2 0 012-2h4a2 2 0 012 2v12a4 4 0 01-4 4zm0 0h12a2 2 0 002-2v-4a2 2 0 00-2-2h-2.343M11 7.343l1.657-1.657a2 2 0 012.828 0l2.829 2.829a2 2 0 010 2.828l-8.486 8.485M7 17h.01"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Reader Theme</h2>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Color palette shared by the eBook Reader and Speed Reader.</p>
				</div>
			</div>
			<div class="p-5">
				<div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
					{#each epubThemes as theme}
						<button
							type="button"
							onclick={() => updateReaderThemeSetting(theme.id)}
							class="flex flex-col items-center rounded-lg border-2 p-2.5 transition-all {$readerSettings.readerTheme === theme.id ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] hover:border-[var(--color-surface-500)]'}"
						>
							<ThemePreviewSwatch background={theme.bg} foreground={theme.text} sizeClass="mb-1.5 h-8 w-8" />
							<span class="text-xs font-medium text-[var(--color-surface-text)]">{theme.name}</span>
							<span class="font-mono text-[10px] text-[var(--color-surface-text-muted)]">{theme.bg} / {theme.text}</span>
						</button>
					{/each}
					{#if $currentTheme.appearance.customThemes?.length}
						{#each $currentTheme.appearance.customThemes as theme (theme.id)}
							<div class="group relative">
								<button
									type="button"
									onclick={() => updateReaderThemeSetting(theme.id)}
									class="flex w-full flex-col items-center rounded-lg border-2 p-2.5 transition-all {$readerSettings.readerTheme === theme.id ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] hover:border-[var(--color-surface-500)]'}"
								>
									<ThemePreviewSwatch background={theme.background} foreground={theme.foreground} sizeClass="mb-1.5 h-8 w-8" />
									<span class="w-full truncate text-xs font-medium text-[var(--color-surface-text)]">{theme.name}</span>
									<span class="w-full truncate font-mono text-[10px] text-[var(--color-surface-text-muted)]">{theme.background} / {theme.foreground}</span>
								</button>
								<div class="absolute right-1 top-1 flex gap-1 opacity-0 transition-opacity group-hover:opacity-100">
									<button
										type="button"
										onclick={(e) => { e.stopPropagation(); openEditCustomTheme(theme); }}
										class="rounded bg-[var(--color-surface-700)] p-1 text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-600)]"
										title="Edit custom theme"
									>
										<svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"></path>
										</svg>
									</button>
									<button
										type="button"
										onclick={(e) => { e.stopPropagation(); removeCustomTheme(theme.id); }}
										class="rounded bg-red-500/20 p-1 text-red-400 hover:bg-red-500/40"
										title="Delete custom theme"
									>
										<svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
										</svg>
									</button>
								</div>
							</div>
						{/each}
					{/if}
					<button
						type="button"
						onclick={openAddCustomTheme}
						class="flex flex-col items-center justify-center rounded-lg border-2 border-dashed border-[var(--color-surface-border)] p-2.5 transition-all hover:border-[var(--color-primary-500)]"
					>
						<div class="mb-1.5 flex h-8 w-8 items-center justify-center rounded-full border border-[var(--color-surface-border)]">
							<svg class="h-4 w-4 text-[var(--color-surface-500)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
								<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6v6m0 0v6m0-6h6m-6 0H6"></path>
							</svg>
						</div>
						<span class="text-xs text-[var(--color-surface-text)]">Custom</span>
					</button>
				</div>
			</div>
		</div>

	{:else if activeSection === 'epub'}
		<!-- eBook Reader Settings -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center space-x-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253"></path>
					</svg>
				</div>
				<div>
					<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">eBook Reader</h2>
					<p class="mt-0.5 text-sm leading-5 text-[var(--color-surface-text-muted)]">Typography and layout for EPUB, FB2, MOBI, AZW3, and TXT formats</p>
				</div>
			</div>

			<div class="divide-y divide-[var(--color-surface-border)] p-5">
				<!-- Typography -->
				<div class="pb-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Typography</h3>
					<div class="settings-field-grid">
						<div class="min-w-0">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Family</div>
							<div class="flex flex-wrap gap-2">
								{#each fontFamilies as font}
									<button
										type="button"
										onclick={() => updateEpubSetting('fontFamily', font.id)}
										class="rounded-lg border-2 px-3 py-1.5 text-sm text-[var(--color-surface-text)] transition-all {$readerSettings.epub.fontFamily === font.id ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] hover:border-[var(--color-surface-500)]'}"
										style="font-family: {font.family}"
									>
										{font.name}
									</button>
								{/each}
							</div>
						</div>

						<div class="min-w-0">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Thickness</div>
							<div class="flex flex-wrap gap-2">
								{#each fontWeightOptions as option}
									<button
										type="button"
										onclick={() => updateEpubSetting('fontWeight', option.value)}
										class="rounded-lg border-2 px-3 py-1.5 text-sm text-[var(--color-surface-text)] transition-all {$readerSettings.epub.fontWeight === option.value ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] hover:border-[var(--color-surface-500)]'}"
										style="font-weight: {option.value};"
									>
										{option.label}
									</button>
								{/each}
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Size</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateEpubSetting('fontSize', Math.max(10, $readerSettings.epub.fontSize - 1))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-12 text-center tabular-nums text-[var(--color-surface-text)]">{$readerSettings.epub.fontSize}px</span>
								<button
									type="button"
									onclick={() => updateEpubSetting('fontSize', Math.min(32, $readerSettings.epub.fontSize + 1))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Line Height</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateEpubSetting('lineHeight', Math.max(1.0, Number(($readerSettings.epub.lineHeight - 0.1).toFixed(1))))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-12 text-center tabular-nums text-[var(--color-surface-text)]">{$readerSettings.epub.lineHeight.toFixed(1)}</span>
								<button
									type="button"
									onclick={() => updateEpubSetting('lineHeight', Math.min(3.0, Number(($readerSettings.epub.lineHeight + 0.1).toFixed(1))))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Text Alignment</div>
							<div class="inline-flex flex-wrap gap-1">
								<button
									type="button"
									onclick={() => updateEpubSetting('justify', false)}
									aria-pressed={$readerSettings.epub.justify === false}
									class="settings-choice"
								>
									Left
								</button>
								<button
									type="button"
									onclick={() => updateEpubSetting('justify', true)}
									aria-pressed={$readerSettings.epub.justify === true}
									class="settings-choice"
								>
									Justified
								</button>
							</div>
						</div>

						<label for="hyphenate" class="settings-toggle-row self-end">
							<span class="text-sm font-medium text-[var(--color-surface-text)]">Enable Hyphenation</span>
							<input type="checkbox" id="hyphenate" checked={$readerSettings.epub.hyphenate} onchange={(e) => updateEpubSetting('hyphenate', e.currentTarget.checked)} class="settings-switch" />
						</label>
					</div>
				</div>

				<!-- Page Layout -->
				<div class="pt-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Page Layout & Controls</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Flow</div>
							<div class="inline-flex flex-wrap gap-1">
								<button
									type="button"
									onclick={() => updateEpubSetting('flow', 'paginated')}
									aria-pressed={$readerSettings.epub.flow === 'paginated'}
									class="settings-choice"
								>
									Paginated
								</button>
								<button
									type="button"
									onclick={() => updateEpubSetting('flow', 'scrolled')}
									aria-pressed={$readerSettings.epub.flow === 'scrolled'}
									class="settings-choice"
								>
									Scrolled
								</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Column Gap: {$readerSettings.epub.gap}%</div>
							<input
								type="range"
								min="0"
								max="20"
								value={$readerSettings.epub.gap}
								oninput={(e) => updateEpubSetting('gap', parseInt(e.currentTarget.value))}
								class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
							/>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Max Width: {$readerSettings.epub.maxInlineSize}px</div>
							<input
								type="range"
								min="400"
								max="1200"
								step="20"
								value={$readerSettings.epub.maxInlineSize}
								oninput={(e) => updateEpubSetting('maxInlineSize', parseInt(e.currentTarget.value))}
								class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
							/>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Max Height: {$readerSettings.epub.maxBlockSize}px</div>
							<input
								type="range"
								min="400"
								max="2000"
								step="40"
								value={$readerSettings.epub.maxBlockSize}
								oninput={(e) => updateEpubSetting('maxBlockSize', parseInt(e.currentTarget.value))}
								class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
							/>
						</div>
					</div>
					<label for="epub-auto-hide-controls" class="mt-4 settings-toggle-row">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Auto-hide Controls</span>
						<input type="checkbox" id="epub-auto-hide-controls" checked={$readerSettings.epub.autoHideControls} onchange={(e) => updateEpubSetting('autoHideControls', e.currentTarget.checked)} class="settings-switch" />
					</label>
				</div>
			</div>
		</div>

	{:else if activeSection === 'pdf'}
		<!-- PDF Reader Settings -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center space-x-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z"></path>
					</svg>
				</div>
				<div>
					<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">PDF Reader</h2>
					<p class="mt-0.5 text-sm leading-5 text-[var(--color-surface-text-muted)]">Default appearance and viewport sizing for PDF documents</p>
				</div>
			</div>

			<div class="space-y-5 p-5">
				<div class="settings-field-grid">
					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">View Mode</div>
						<ChoiceChips
							label="PDF view mode"
							value={$readerSettings.pdf.viewMode}
							options={pdfViewModeOptions}
							onchange={(value) => updatePdfSetting('viewMode', value)}
						/>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Opening Size</div>
						<ChoiceChips
							label="PDF opening size"
							value={$readerSettings.pdf.openingFitMode}
							options={pdfOpeningFitOptions}
							onchange={(value) => updatePdfSetting('openingFitMode', value)}
						/>
					</div>
				</div>

				<div class="divide-y divide-[var(--color-surface-border)] border-t border-[var(--color-surface-border)]">
					<label for="pdfAutoHideControls" class="flex items-center justify-between gap-4 py-3.5">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Auto-hide Controls</span>
						<input type="checkbox" id="pdfAutoHideControls" checked={$readerSettings.pdf.autoHideControls} onchange={(e) => updatePdfSetting('autoHideControls', e.currentTarget.checked)} class="settings-switch" />
					</label>
					<label for="pdfStandardFullscreen" class="flex items-center justify-between gap-4 pt-3.5">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Use Standard Fullscreen</span>
						<input type="checkbox" id="pdfStandardFullscreen" checked={$readerSettings.pdf.useStandardFullscreen} onchange={(e) => updatePdfSetting('useStandardFullscreen', e.currentTarget.checked)} class="settings-switch" />
					</label>
				</div>
			</div>
		</div>

	{:else if activeSection === 'cbx'}
		<!-- Comic Reader Settings -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center space-x-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2 1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
					</svg>
				</div>
				<div>
					<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">Comic Book Reader</h2>
					<p class="mt-0.5 text-sm leading-5 text-[var(--color-surface-text-muted)]">Global defaults for CBZ, CBR, CB7, and CBT. Comics with saved reading settings keep their own choices.</p>
				</div>
			</div>

			<div class="divide-y divide-[var(--color-surface-border)] p-5">
				<div class="pb-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Display</h3>
					<div class="settings-field-grid">
						{#if $readerSettings.cbx.scrollMode === 'paginated'}
							<div>
								<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Page Spread</div>
								<ChoiceChips label="Page spread" value={$readerSettings.cbx.pageSpread} options={[{ id: 'off', name: 'Off' }, { id: 'even', name: 'Even' }, { id: 'odd', name: 'Odd' }]} onchange={(value) => updateCbxSetting('pageSpread', value)} />
							</div>
						{/if}

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Page Size</div>
							<ChoiceChips label="Page size" value={$readerSettings.cbx.fitMode} options={cbxFitModes.filter((mode) => mode.id !== 'automatic')} onchange={(value) => updateCbxSetting('fitMode', value)} />
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Scroll Mode</div>
							<ChoiceChips label="Scroll mode" value={$readerSettings.cbx.scrollMode} options={cbxScrollModes} onchange={(value) => updateCbxSetting('scrollMode', value)} />
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Reading Direction</div>
							<ChoiceChips label="Reading direction" value={$readerSettings.cbx.readingDirection} options={[{ id: 'ltr', name: 'Left to right' }, { id: 'rtl', name: 'Right to left' }]} onchange={(value) => updateCbxSetting('readingDirection', value)} />
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Background Color</div>
							<div class="flex items-center space-x-2">
								<input
									type="color"
									value={$readerSettings.cbx.backgroundColor}
									oninput={(e) => updateCbxSetting('backgroundColor', e.currentTarget.value)}
									class="h-10 w-10 cursor-pointer rounded"
								/>
								<span class="font-mono text-sm text-[var(--color-surface-text)]">{$readerSettings.cbx.backgroundColor}</span>
							</div>
						</div>

						{#if $readerSettings.cbx.scrollMode === 'long-strip' || $readerSettings.cbx.scrollMode === 'infinite'}
							<div>
								<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">
									Strip Max Width: {$readerSettings.cbx.stripMaxWidthPercent}%
								</div>
								<input
									type="range"
									min="50"
									max="100"
									value={$readerSettings.cbx.stripMaxWidthPercent}
									oninput={(e) => updateCbxSetting('stripMaxWidthPercent', parseInt(e.currentTarget.value))}
									class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
								/>
								<div class="mt-1 flex justify-between text-xs text-[var(--color-surface-text-muted)]">
									<span>50%</span>
									<span>100%</span>
								</div>
							</div>
						{/if}
					</div>
				</div>

				<div class="py-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Image Adjustments</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Brightness: {$readerSettings.cbx.vibrance}%</div>
							<input
								type="range"
								min="0"
								max="200"
								value={$readerSettings.cbx.vibrance}
								oninput={(e) => updateCbxSetting('vibrance', parseInt(e.currentTarget.value))}
								class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
							/>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Saturation: {$readerSettings.cbx.saturation}%</div>
							<input
								type="range"
								min="0"
								max="200"
								value={$readerSettings.cbx.saturation}
								oninput={(e) => updateCbxSetting('saturation', parseInt(e.currentTarget.value))}
								class="h-2 w-full cursor-pointer appearance-none rounded-lg bg-[var(--color-surface-700)]"
							/>
						</div>
					</div>
				</div>

				<div class="py-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Navigation & Interaction</h3>
					<ComicReadingOptions settings={$readerSettings.cbx} onchange={updateCbxSetting} />
				</div>

				<div class="divide-y divide-[var(--color-surface-border)] pt-2">
					<label class="flex items-center justify-between gap-4 py-3">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Show page arrows on desktop</span>
						<input type="checkbox" checked={$readerSettings.cbx.showNavigationArrowsDesktop} onchange={(e) => updateCbxSetting('showNavigationArrowsDesktop', e.currentTarget.checked)} class="settings-switch" />
					</label>
					<label class="flex items-center justify-between gap-4 py-3">
						<span>
							<span class="block text-sm font-medium text-[var(--color-surface-text)]">Show page arrows on mobile</span>
							<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Applies to all comics on screens up to 768px wide.</span>
						</span>
						<input type="checkbox" checked={$readerSettings.cbx.showNavigationArrowsMobile} onchange={(e) => updateCbxSetting('showNavigationArrowsMobile', e.currentTarget.checked)} class="settings-switch" />
					</label>
					<label for="cbx-auto-hide-controls" class="flex items-center justify-between gap-4 pt-3">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Auto-hide Controls</span>
						<input type="checkbox" id="cbx-auto-hide-controls" checked={$readerSettings.cbx.autoHideControls} onchange={(e) => updateCbxSetting('autoHideControls', e.currentTarget.checked)} class="settings-switch" />
					</label>
				</div>
			</div>
		</div>

	{:else if activeSection === 'speed'}
		<!-- Speed Reader Settings -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center space-x-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 10V3L4 14h7v7l9-11h-7z"></path>
					</svg>
				</div>
				<div>
					<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">Speed Reader</h2>
					<p class="mt-0.5 text-sm leading-5 text-[var(--color-surface-text-muted)]">RSVP speed reading pace, typography, and focus cues</p>
				</div>
			</div>

			<div class="divide-y divide-[var(--color-surface-border)] p-5">
				<div class="pb-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Reading Pace</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Words Per Minute</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wpm', Math.max(100, $readerSettings.speedReader.wpm - 25))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-16 text-center font-mono text-[var(--color-surface-text)]">{$readerSettings.speedReader.wpm}</span>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wpm', Math.min(1200, $readerSettings.speedReader.wpm + 25))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Sentence Pause</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('sentencePause', Math.max(100, $readerSettings.speedReader.sentencePause - 50))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-16 text-center tabular-nums text-[var(--color-surface-text)]">{$readerSettings.speedReader.sentencePause}ms</span>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('sentencePause', Math.min(500, $readerSettings.speedReader.sentencePause + 50))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>
					</div>
				</div>

				<div class="py-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Typography</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Word Size</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wordSize', Math.max(24, $readerSettings.speedReader.wordSize - 4))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-12 text-center tabular-nums text-[var(--color-surface-text)]">{$readerSettings.speedReader.wordSize}px</span>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wordSize', Math.min(72, $readerSettings.speedReader.wordSize + 4))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Thickness</div>
							<select
								value={$readerSettings.speedReader.fontWeight}
								onchange={(e) => updateSpeedReaderSetting('fontWeight', parseInt(e.currentTarget.value))}
								class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
							>
								{#each fontWeightOptions as option}
									<option value={option.value}>{option.label}</option>
								{/each}
							</select>
						</div>
					</div>
				</div>

				<div class="pt-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Focus Cues</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Focal Point</div>
							<div class="flex items-center space-x-2">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('focalPoint', Math.max(0.2, Number(($readerSettings.speedReader.focalPoint - 0.02).toFixed(2))))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>−</button>
								<span class="w-12 text-center tabular-nums text-[var(--color-surface-text)]">{($readerSettings.speedReader.focalPoint * 100).toFixed(0)}%</span>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('focalPoint', Math.min(0.6, Number(($readerSettings.speedReader.focalPoint + 0.02).toFixed(2))))}
									class="flex h-8 w-8 items-center justify-center rounded border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)]"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Focus Indicator</div>
							<select
								value={$readerSettings.speedReader.focusIndicator}
								onchange={(e) => updateSpeedReaderSetting('focusIndicator', e.currentTarget.value)}
								class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
							>
								<option value="off">Off</option>
								<option value="lines">Lines</option>
								<option value="arrows">Arrows</option>
							</select>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Accent Color</div>
							<div class="flex items-center space-x-3">
								<input
									type="color"
									value={$readerSettings.speedReader.accentColor}
									onchange={(e) => updateSpeedReaderSetting('accentColor', e.currentTarget.value)}
									class="h-10 w-10 cursor-pointer rounded"
								/>
								<span class="font-mono text-sm text-[var(--color-surface-text)]">{$readerSettings.speedReader.accentColor}</span>
							</div>
						</div>

						<label for="accent-enabled" class="settings-toggle-row">
							<span class="text-sm font-medium text-[var(--color-surface-text)]">Enable Accent Character</span>
							<input type="checkbox" id="accent-enabled" checked={$readerSettings.speedReader.accentEnabled} onchange={(e) => updateSpeedReaderSetting('accentEnabled', e.currentTarget.checked)} class="settings-switch" />
						</label>

						<label for="horizontal-bars" class="settings-toggle-row">
							<span class="text-sm font-medium text-[var(--color-surface-text)]">Show Horizontal Focus Lines</span>
							<input type="checkbox" id="horizontal-bars" checked={$readerSettings.speedReader.horizontalBars} onchange={(e) => updateSpeedReaderSetting('horizontalBars', e.currentTarget.checked)} class="settings-switch" />
						</label>
					</div>
				</div>
			</div>
		</div>

	{:else if activeSection === 'audio'}
		<!-- Audio Reader Settings -->
		<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
			<div class="flex items-center space-x-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div class="flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 19V6l12-3v13M9 19c0 1.105-1.343 2-3 2s-3-.895-3-2 1.343-2 3-2 3 .895 3 2zm12-3c0 1.105-1.343 2-3 2s-3-.895-3-2 1.343-2 3-2 3 .895 3 2zM9 10l12-3"></path>
					</svg>
				</div>
				<div>
					<h2 class="text-lg font-semibold text-[var(--color-surface-text)]">Audio</h2>
					<p class="mt-0.5 text-sm leading-5 text-[var(--color-surface-text-muted)]">Playback speed, skip intervals, and queue behavior</p>
				</div>
			</div>

			<div class="space-y-5 p-5">
				<div class="settings-field-grid">
					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Spoken Audio Speed</div>
						<select
							value={String(Number($readerSettings.audio.playbackSpeed) || 1)}
							onchange={(e) => updateAudioSetting('playbackSpeed', parseFloat(e.currentTarget.value))}
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
						>
							<option value="0.5">0.5x</option>
							<option value="0.75">0.75x</option>
							<option value="1">1.0x (Normal)</option>
							<option value="1.25">1.25x</option>
							<option value="1.5">1.5x</option>
							<option value="1.75">1.75x</option>
							<option value="2">2.0x</option>
							<option value="2.5">2.5x</option>
							<option value="3">3.0x</option>
						</select>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Music Speed</div>
						<select value={String(Number($readerSettings.audio.musicPlaybackSpeed) || 1)} onchange={(e) => updateAudioSetting('musicPlaybackSpeed', parseFloat(e.currentTarget.value))} class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]">
							<option value="0.75">0.75x</option><option value="1">1.0x (Normal)</option><option value="1.25">1.25x</option><option value="1.5">1.5x</option><option value="2">2.0x</option>
						</select>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Skip Backward</div>
						<select value={String($readerSettings.audio.skipBackward)} onchange={(e) => updateAudioSetting('skipBackward', Number(e.currentTarget.value))} class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]">
							{#each skipIntervalOptions as option}<option value={option.value}>{option.label}</option>{/each}
						</select>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Skip Forward</div>
						<select value={String($readerSettings.audio.skipForward)} onchange={(e) => updateAudioSetting('skipForward', Number(e.currentTarget.value))} class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]">
							{#each skipIntervalOptions as option}<option value={option.value}>{option.label}</option>{/each}
						</select>
					</div>
				</div>

				<div class="divide-y divide-[var(--color-surface-border)] border-t border-[var(--color-surface-border)]">
					<label for="auto-advance" class="flex items-center justify-between gap-4 py-3.5">
						<span>
							<span class="block text-sm font-medium text-[var(--color-surface-text)]">Continue Through Queue</span>
							<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Start the next queued track when the current track ends.</span>
						</span>
						<input type="checkbox" id="auto-advance" checked={$readerSettings.audio.autoAdvance} onchange={(e) => updateAudioSetting('autoAdvance', e.currentTarget.checked)} class="settings-switch" />
					</label>

					<label for="confirm-queue-duplicates" class="flex items-center justify-between gap-4 pt-3.5">
						<span>
							<span class="block text-sm font-medium text-[var(--color-surface-text)]">Ask Before Adding Queue Duplicates</span>
							<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Confirm before adding another copy of an audio file that is already queued.</span>
						</span>
						<input type="checkbox" id="confirm-queue-duplicates" checked={$readerSettings.audio.confirmQueueDuplicates} onchange={(e) => updateAudioSetting('confirmQueueDuplicates', e.currentTarget.checked)} class="settings-switch" />
					</label>
				</div>
			</div>
		</div>
	{/if}
</div>

<CustomThemeEditor
	open={showCustomThemeEditor}
	editingTheme={editingCustomTheme}
	onCancel={() => {
		showCustomThemeEditor = false;
		editingCustomTheme = null;
	}}
	onSave={handleSaveCustomTheme}
/>
