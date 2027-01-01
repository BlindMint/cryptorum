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

	const fontFamilyChoices = fontFamilies.map((font) => ({
		id: font.id,
		name: font.name,
		style: `font-family: ${font.family};`
	}));

	const fontWeightChoices = fontWeightOptions.map((option) => ({
		id: String(option.value),
		name: option.label,
		style: `font-weight: ${option.value};`
	}));

	const skipIntervalChoices = skipIntervalOptions.map((option) => ({
		id: String(option.value),
		name: option.label
	}));

	const cbxBackgroundPresets = [
		{ color: '#000000', label: 'Black' },
		{ color: '#1a1d24', label: 'Charcoal' },
		{ color: '#e5e7eb', label: 'Light' },
		{ color: '#e8dec8', label: 'Sepia' }
	] as const;

	const speedAccentPresets = [
		{ color: '#ef4444', label: 'Red' },
		{ color: '#f97316', label: 'Orange' },
		{ color: '#eab308', label: 'Amber' },
		{ color: '#22c55e', label: 'Green' },
		{ color: '#38bdf8', label: 'Sky' }
	] as const;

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
							<ChoiceChips
								label="eBook font family"
								value={$readerSettings.epub.fontFamily}
								options={fontFamilyChoices}
								onchange={(value) => updateEpubSetting('fontFamily', value)}
							/>
						</div>

						<div class="min-w-0">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Weight</div>
							<ChoiceChips
								label="eBook font weight"
								columns={2}
								value={String($readerSettings.epub.fontWeight)}
								options={fontWeightChoices}
								onchange={(value) => updateEpubSetting('fontWeight', Number(value))}
							/>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-epub-font-size" class="text-sm font-medium text-[var(--color-surface-text)]">Font Size</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.epub.fontSize}px</span>
							</div>
							<div class="reader-range-row">
								<button
									type="button"
									onclick={() => updateEpubSetting('fontSize', Math.max(10, $readerSettings.epub.fontSize - 1))}
									class="reader-step-btn"
									aria-label="Decrease font size"
								>−</button>
								<input
									id="settings-epub-font-size"
									type="range"
									min="10"
									max="32"
									value={$readerSettings.epub.fontSize}
									oninput={(e) => updateEpubSetting('fontSize', parseInt(e.currentTarget.value))}
									class="reader-range-input"
								/>
								<button
									type="button"
									onclick={() => updateEpubSetting('fontSize', Math.min(32, $readerSettings.epub.fontSize + 1))}
									class="reader-step-btn"
									aria-label="Increase font size"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-epub-line-height" class="text-sm font-medium text-[var(--color-surface-text)]">Line Height</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.epub.lineHeight.toFixed(1)}</span>
							</div>
							<div class="reader-range-row">
								<button
									type="button"
									onclick={() => updateEpubSetting('lineHeight', Math.max(1.0, Number(($readerSettings.epub.lineHeight - 0.1).toFixed(1))))}
									class="reader-step-btn"
									aria-label="Decrease line height"
								>−</button>
								<input
									id="settings-epub-line-height"
									type="range"
									min="1.0"
									max="2.2"
									step="0.1"
									value={$readerSettings.epub.lineHeight}
									oninput={(e) => updateEpubSetting('lineHeight', parseFloat(e.currentTarget.value))}
									class="reader-range-input"
								/>
								<button
									type="button"
									onclick={() => updateEpubSetting('lineHeight', Math.min(2.2, Number(($readerSettings.epub.lineHeight + 0.1).toFixed(1))))}
									class="reader-step-btn"
									aria-label="Increase line height"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Text Alignment</div>
							<ChoiceChips
								label="eBook text alignment"
								columns={2}
								value={$readerSettings.epub.justify ? 'justified' : 'left'}
								options={[{ id: 'left', name: 'Left' }, { id: 'justified', name: 'Justified' }]}
								onchange={(value) => updateEpubSetting('justify', value === 'justified')}
							/>
						</div>

						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Publisher Layout</div>
							<ChoiceChips
								label="eBook publisher layout"
								columns={2}
								value={$readerSettings.epub.originalLayout ? 'original' : 'custom'}
								options={[{ id: 'custom', name: 'Custom' }, { id: 'original', name: 'Original' }]}
								onchange={(value) => updateEpubSetting('originalLayout', value === 'original')}
							/>
						</div>
					</div>
				</div>

				<!-- Display & Layout -->
				<div class="py-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Display &amp; Layout</h3>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Reading Mode</div>
							<ChoiceChips
								label="eBook reading mode"
								columns={2}
								value={$readerSettings.epub.continuousMode ? 'scrolled' : 'paged'}
								options={[{ id: 'paged', name: 'Paged' }, { id: 'scrolled', name: 'Scrolled' }]}
								onchange={(value) => {
									const scrolled = value === 'scrolled';
									readerSettings.updateEpub({
										continuousMode: scrolled,
										flow: scrolled ? 'scrolled' : 'paginated'
									});
									markAutoSaved();
								}}
							/>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-epub-max-width" class="text-sm font-medium text-[var(--color-surface-text)]">Max Width</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.epub.continuousMaxWidth}px</span>
							</div>
							<div class="reader-range-row">
								<button
									type="button"
									onclick={() => updateEpubSetting('continuousMaxWidth', Math.max(200, $readerSettings.epub.continuousMaxWidth - 40))}
									class="reader-step-btn"
									aria-label="Decrease max width"
								>−</button>
								<input
									id="settings-epub-max-width"
									type="range"
									min="200"
									max="1600"
									step="40"
									value={$readerSettings.epub.continuousMaxWidth}
									oninput={(e) => updateEpubSetting('continuousMaxWidth', parseInt(e.currentTarget.value))}
									class="reader-range-input"
								/>
								<button
									type="button"
									onclick={() => updateEpubSetting('continuousMaxWidth', Math.min(1600, $readerSettings.epub.continuousMaxWidth + 40))}
									class="reader-step-btn"
									aria-label="Increase max width"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-epub-brightness" class="text-sm font-medium text-[var(--color-surface-text)]">Brightness</label>
								<div class="flex items-center gap-2">
									{#if $readerSettings.epub.brightness !== 100}
										<button type="button" class="reader-section-action" onclick={() => updateEpubSetting('brightness', 100)}>Reset</button>
									{/if}
									<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.epub.brightness}%</span>
								</div>
							</div>
							<input
								id="settings-epub-brightness"
								type="range"
								min="50"
								max="150"
								value={$readerSettings.epub.brightness}
								oninput={(e) => updateEpubSetting('brightness', parseInt(e.currentTarget.value))}
								class="reader-range-input w-full"
							/>
						</div>
					</div>

					<div class="mt-4 space-y-3 border-t border-[var(--color-surface-border)] pt-4">
						<label for="settings-epub-show-images" class="settings-toggle-row">
							<span class="text-sm font-medium text-[var(--color-surface-text)]">Show Images</span>
							<input type="checkbox" id="settings-epub-show-images" checked={$readerSettings.epub.showImages !== false} onchange={(e) => updateEpubSetting('showImages', e.currentTarget.checked)} class="settings-switch" />
						</label>
						{#if $readerSettings.epub.showImages !== false}
							<div class="settings-field-grid border-l-2 border-[var(--color-surface-border)] pl-4">
								<div>
									<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Image Size</div>
									<ChoiceChips
										label="eBook image size"
										columns={3}
										value={$readerSettings.epub.imageSize || 'fit-width'}
										options={[
											{ id: 'fit-width', name: 'Width' },
											{ id: 'fit-page', name: 'Page' },
											{ id: 'actual-size', name: 'Actual' }
										]}
										onchange={(value) => updateEpubSetting('imageSize', value)}
									/>
								</div>
								<div>
									<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Image Filter</div>
									<ChoiceChips
										label="eBook image filter"
										columns={2}
										value={$readerSettings.epub.imageGrayscale ? 'grayscale' : 'color'}
										options={[{ id: 'color', name: 'Color' }, { id: 'grayscale', name: 'Grayscale' }]}
										onchange={(value) => updateEpubSetting('imageGrayscale', value === 'grayscale')}
									/>
								</div>
							</div>
						{/if}
					</div>
				</div>

				<!-- Controls -->
				<div class="divide-y divide-[var(--color-surface-border)] pt-2">
					<label for="hyphenate" class="flex items-center justify-between gap-4 py-3">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Enable Hyphenation</span>
						<input type="checkbox" id="hyphenate" checked={$readerSettings.epub.hyphenate} onchange={(e) => updateEpubSetting('hyphenate', e.currentTarget.checked)} class="settings-switch" />
					</label>
					<label for="epub-auto-hide-controls" class="flex items-center justify-between gap-4 py-3">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Auto-hide Controls</span>
						<input type="checkbox" id="epub-auto-hide-controls" checked={$readerSettings.epub.autoHideControls} onchange={(e) => updateEpubSetting('autoHideControls', e.currentTarget.checked)} class="settings-switch" />
					</label>
					<label for="epub-standard-fullscreen" class="flex items-center justify-between gap-4 pt-3">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Use Browser Fullscreen</span>
						<input type="checkbox" id="epub-standard-fullscreen" checked={$readerSettings.epub.useStandardFullscreen} onchange={(e) => updateEpubSetting('useStandardFullscreen', e.currentTarget.checked)} class="settings-switch" />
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
							<div class="flex flex-wrap items-center gap-2">
								{#each cbxBackgroundPresets as preset}
									<button
										type="button"
										onclick={() => updateCbxSetting('backgroundColor', preset.color)}
										title={preset.label}
										aria-label={`${preset.label} background`}
										class="flex h-8 w-8 items-center justify-center rounded-lg border p-0.5 transition-colors {$readerSettings.cbx.backgroundColor.toLowerCase() === preset.color ? 'border-[var(--color-primary-500)] ring-2 ring-[var(--color-primary-500)]/30' : 'border-[var(--color-surface-border)] hover:border-[var(--color-primary-400)]'}"
									>
										<span class="h-full w-full rounded-[5px] border border-white/15" style="background-color: {preset.color};"></span>
									</button>
								{/each}
								<input
									type="color"
									value={$readerSettings.cbx.backgroundColor}
									oninput={(e) => updateCbxSetting('backgroundColor', e.currentTarget.value)}
									aria-label="Pick comic background color"
									class="h-8 w-8 cursor-pointer rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-0.5"
								/>
								<input
									type="text"
									value={$readerSettings.cbx.backgroundColor}
									oninput={(e) => updateCbxSetting('backgroundColor', e.currentTarget.value)}
									aria-label="Comic background hex color"
									class="w-28 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)] focus:border-[var(--color-primary-500)] focus:outline-none"
								/>
							</div>
						</div>

						{#if $readerSettings.cbx.scrollMode === 'long-strip' || $readerSettings.cbx.scrollMode === 'infinite'}
							<div>
								<div class="mb-2 flex items-center justify-between gap-2">
									<label for="settings-cbx-strip-width" class="text-sm font-medium text-[var(--color-surface-text)]">Strip Max Width</label>
									<div class="flex items-center gap-2">
										{#if $readerSettings.cbx.stripMaxWidthPercent !== 100}
											<button type="button" class="reader-section-action" onclick={() => updateCbxSetting('stripMaxWidthPercent', 100)}>Reset</button>
										{/if}
										<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.cbx.stripMaxWidthPercent}%</span>
									</div>
								</div>
								<input
									id="settings-cbx-strip-width"
									type="range"
									min="50"
									max="150"
									value={$readerSettings.cbx.stripMaxWidthPercent}
									oninput={(e) => updateCbxSetting('stripMaxWidthPercent', parseInt(e.currentTarget.value))}
									class="reader-range-input w-full"
								/>
							</div>
						{/if}
					</div>
				</div>

				<div class="py-5">
					<div class="mb-4 flex items-center justify-between gap-2">
						<h3 class="text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Image Adjustments</h3>
						{#if $readerSettings.cbx.vibrance !== 100 || $readerSettings.cbx.saturation !== 100 || $readerSettings.cbx.grayscale || $readerSettings.cbx.invertColors}
							<button
								type="button"
								class="reader-section-action"
								onclick={() => {
									readerSettings.updateCbx({ vibrance: 100, saturation: 100, grayscale: false, invertColors: false });
									markAutoSaved();
								}}
							>
								Reset
							</button>
						{/if}
					</div>
					<div class="settings-field-grid">
						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-cbx-brightness" class="text-sm font-medium text-[var(--color-surface-text)]">Brightness</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.cbx.vibrance}%</span>
							</div>
							<input
								id="settings-cbx-brightness"
								type="range"
								min="0"
								max="200"
								value={$readerSettings.cbx.vibrance}
								oninput={(e) => updateCbxSetting('vibrance', parseInt(e.currentTarget.value))}
								class="reader-range-input w-full"
							/>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-cbx-saturation" class="text-sm font-medium text-[var(--color-surface-text)]">Saturation</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.cbx.saturation}%</span>
							</div>
							<input
								id="settings-cbx-saturation"
								type="range"
								min="0"
								max="200"
								value={$readerSettings.cbx.saturation}
								oninput={(e) => updateCbxSetting('saturation', parseInt(e.currentTarget.value))}
								class="reader-range-input w-full"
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
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-speed-wpm" class="text-sm font-medium text-[var(--color-surface-text)]">Words Per Minute</label>
								<span class="font-mono text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.wpm} WPM</span>
							</div>
							<div class="reader-range-row">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wpm', Math.max(100, $readerSettings.speedReader.wpm - 10))}
									class="reader-step-btn"
									aria-label="Decrease speed"
								>−</button>
								<input
									id="settings-speed-wpm"
									type="range"
									min="100"
									max="1000"
									step="10"
									value={$readerSettings.speedReader.wpm}
									oninput={(e) => updateSpeedReaderSetting('wpm', parseInt(e.currentTarget.value))}
									class="reader-range-input"
								/>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wpm', Math.min(1000, $readerSettings.speedReader.wpm + 10))}
									class="reader-step-btn"
									aria-label="Increase speed"
								>+</button>
							</div>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-speed-word-size" class="text-sm font-medium text-[var(--color-surface-text)]">Word Size</label>
								<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.wordSize}px</span>
							</div>
							<div class="reader-range-row">
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wordSize', Math.max(24, $readerSettings.speedReader.wordSize - 4))}
									class="reader-step-btn"
									aria-label="Decrease word size"
								>−</button>
								<input
									id="settings-speed-word-size"
									type="range"
									min="24"
									max="144"
									step="4"
									value={$readerSettings.speedReader.wordSize}
									oninput={(e) => updateSpeedReaderSetting('wordSize', parseInt(e.currentTarget.value))}
									class="reader-range-input"
								/>
								<button
									type="button"
									onclick={() => updateSpeedReaderSetting('wordSize', Math.min(144, $readerSettings.speedReader.wordSize + 4))}
									class="reader-step-btn"
									aria-label="Increase word size"
								>+</button>
							</div>
						</div>
					</div>

					<div class="mt-4 divide-y divide-[var(--color-surface-border)] border-t border-[var(--color-surface-border)]">
						<label for="settings-speed-word-count" class="flex items-center justify-between gap-4 py-3">
							<span>
								<span class="block text-sm font-medium text-[var(--color-surface-text)]">Show Word Count</span>
								<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Show current and total words beside the progress bar.</span>
							</span>
							<input type="checkbox" id="settings-speed-word-count" checked={$readerSettings.speedReader.showWordCount} onchange={(e) => updateSpeedReaderSetting('showWordCount', e.currentTarget.checked)} class="settings-switch" />
						</label>
						<div class="pt-3">
							<label for="settings-speed-auto-pause" class="flex items-center justify-between gap-4">
								<span>
									<span class="block text-sm font-medium text-[var(--color-surface-text)]">Auto Sentence Pause</span>
									<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Calculate pause duration automatically from WPM.</span>
								</span>
								<input type="checkbox" id="settings-speed-auto-pause" checked={$readerSettings.speedReader.autoSentencePause} onchange={(e) => updateSpeedReaderSetting('autoSentencePause', e.currentTarget.checked)} class="settings-switch" />
							</label>
							{#if !$readerSettings.speedReader.autoSentencePause}
								<div class="mt-3 max-w-md border-l-2 border-[var(--color-surface-border)] pl-4">
									<div class="mb-2 flex items-center justify-between gap-2">
										<label for="settings-speed-sentence-pause" class="text-sm font-medium text-[var(--color-surface-text)]">Sentence Pause</label>
										<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.sentencePause}ms</span>
									</div>
									<input
										id="settings-speed-sentence-pause"
										type="range"
										min="50"
										max="1000"
										step="50"
										value={$readerSettings.speedReader.sentencePause}
										oninput={(e) => updateSpeedReaderSetting('sentencePause', parseInt(e.currentTarget.value))}
										class="reader-range-input w-full"
									/>
								</div>
							{/if}
						</div>
					</div>
				</div>

				<div class="py-5">
					<h3 class="mb-4 text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Typography</h3>
					<div class="settings-field-grid">
						<div class="min-w-0">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Family</div>
							<ChoiceChips
								label="Speed reader font family"
								value={$readerSettings.speedReader.fontFamily}
								options={fontFamilyChoices}
								onchange={(value) => updateSpeedReaderSetting('fontFamily', value)}
							/>
						</div>

						<div class="min-w-0">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Font Thickness</div>
							<ChoiceChips
								label="Speed reader font thickness"
								columns={2}
								value={String($readerSettings.speedReader.fontWeight)}
								options={fontWeightChoices}
								onchange={(value) => updateSpeedReaderSetting('fontWeight', Number(value))}
							/>
						</div>

						<div>
							<div class="mb-2 flex items-center justify-between gap-2">
								<label for="settings-speed-letter-spacing" class="text-sm font-medium text-[var(--color-surface-text)]">Letter Spacing</label>
								<div class="flex items-center gap-2">
									{#if $readerSettings.speedReader.letterSpacing !== 0}
										<button type="button" class="reader-section-action" onclick={() => updateSpeedReaderSetting('letterSpacing', 0)}>Reset</button>
									{/if}
									<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.letterSpacing}px</span>
								</div>
							</div>
							<input
								id="settings-speed-letter-spacing"
								type="range"
								min="-2"
								max="10"
								step="0.5"
								value={$readerSettings.speedReader.letterSpacing}
								oninput={(e) => updateSpeedReaderSetting('letterSpacing', parseFloat(e.currentTarget.value))}
								class="reader-range-input w-full"
							/>
						</div>
					</div>
				</div>

				<div class="space-y-4 pt-5">
					<h3 class="text-xs font-semibold uppercase tracking-wider text-[var(--color-surface-text-muted)]">Focus Cues</h3>

					<div>
						<label for="settings-speed-center-word" class="flex items-center justify-between gap-4">
							<span>
								<span class="block text-sm font-medium text-[var(--color-surface-text)]">Center Word</span>
								<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Center the entire word instead of aligning to the focal character.</span>
							</span>
							<input type="checkbox" id="settings-speed-center-word" checked={$readerSettings.speedReader.centerWord} onchange={(e) => updateSpeedReaderSetting('centerWord', e.currentTarget.checked)} class="settings-switch" />
						</label>
						{#if !$readerSettings.speedReader.centerWord}
							<div class="mt-3 max-w-md border-l-2 border-[var(--color-surface-border)] pl-4">
								<div class="mb-2 flex items-center justify-between gap-2">
									<label for="settings-speed-focal-point" class="text-sm font-medium text-[var(--color-surface-text)]">Focal Point</label>
									<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{($readerSettings.speedReader.focalPoint * 100).toFixed(0)}%</span>
								</div>
								<input
									id="settings-speed-focal-point"
									type="range"
									min="20"
									max="80"
									value={$readerSettings.speedReader.focalPoint * 100}
									oninput={(e) => updateSpeedReaderSetting('focalPoint', parseInt(e.currentTarget.value) / 100)}
									class="reader-range-input w-full"
								/>
							</div>
						{/if}
					</div>

					<div class="border-t border-[var(--color-surface-border)] pt-4">
						<label for="accent-enabled" class="flex items-center justify-between gap-4">
							<span>
								<span class="block text-sm font-medium text-[var(--color-surface-text)]">Highlight Focal Character</span>
								<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Tint the anchor letter in each word.</span>
							</span>
							<input type="checkbox" id="accent-enabled" checked={$readerSettings.speedReader.accentEnabled} onchange={(e) => updateSpeedReaderSetting('accentEnabled', e.currentTarget.checked)} class="settings-switch" />
						</label>
						{#if $readerSettings.speedReader.accentEnabled}
							<div class="mt-3 border-l-2 border-[var(--color-surface-border)] pl-4">
								<div class="mb-2 text-xs font-medium text-[var(--color-surface-text-muted)]">Accent Color</div>
								<div class="flex flex-wrap items-center gap-2">
									{#each speedAccentPresets as preset}
										<button
											type="button"
											onclick={() => updateSpeedReaderSetting('accentColor', preset.color)}
											title={preset.label}
											aria-label={`${preset.label} accent color`}
											class="flex h-8 w-8 items-center justify-center rounded-lg border p-0.5 transition-colors {$readerSettings.speedReader.accentColor.toLowerCase() === preset.color ? 'border-[var(--color-primary-500)] ring-2 ring-[var(--color-primary-500)]/30' : 'border-[var(--color-surface-border)] hover:border-[var(--color-primary-400)]'}"
										>
											<span class="h-full w-full rounded-[5px]" style="background-color: {preset.color};"></span>
										</button>
									{/each}
									<input
										type="color"
										value={$readerSettings.speedReader.accentColor}
										oninput={(e) => updateSpeedReaderSetting('accentColor', e.currentTarget.value)}
										aria-label="Pick focal accent color"
										class="h-8 w-8 cursor-pointer rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-0.5"
									/>
									<input
										type="text"
										value={$readerSettings.speedReader.accentColor}
										oninput={(e) => updateSpeedReaderSetting('accentColor', e.currentTarget.value)}
										aria-label="Focal accent hex color"
										class="w-28 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)] focus:border-[var(--color-primary-500)] focus:outline-none"
									/>
								</div>
							</div>
						{/if}
					</div>

					<div class="border-t border-[var(--color-surface-border)] pt-4">
						<div class="max-w-md">
							<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Focus Indicator</div>
							<ChoiceChips
								label="Focus indicator"
								columns={3}
								value={$readerSettings.speedReader.focusIndicator}
								options={[
									{ id: 'off', name: 'Off' },
									{ id: 'lines', name: 'Lines' },
									{ id: 'arrows', name: 'Arrows' }
								]}
								onchange={(value) => updateSpeedReaderSetting('focusIndicator', value)}
							/>
						</div>
						{#if $readerSettings.speedReader.focusIndicator !== 'off'}
							<div class="settings-field-grid mt-3 border-l-2 border-[var(--color-surface-border)] pl-4">
								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label for="settings-speed-focus-distance" class="text-sm font-medium text-[var(--color-surface-text)]">Focus Distance</label>
										<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.focusIndicatorDistance}px</span>
									</div>
									<input
										id="settings-speed-focus-distance"
										type="range"
										min="5"
										max="200"
										step="5"
										value={$readerSettings.speedReader.focusIndicatorDistance}
										oninput={(e) => updateSpeedReaderSetting('focusIndicatorDistance', parseInt(e.currentTarget.value))}
										class="reader-range-input w-full"
									/>
								</div>
								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label for="settings-speed-indicator-length" class="text-sm font-medium text-[var(--color-surface-text)]">Indicator Length</label>
										<span class="text-sm tabular-nums text-[var(--color-surface-text-muted)]">{$readerSettings.speedReader.focusIndicatorLength}px</span>
									</div>
									<input
										id="settings-speed-indicator-length"
										type="range"
										min="2"
										max="80"
										step="2"
										value={$readerSettings.speedReader.focusIndicatorLength}
										oninput={(e) => updateSpeedReaderSetting('focusIndicatorLength', parseInt(e.currentTarget.value))}
										class="reader-range-input w-full"
									/>
								</div>
							</div>
						{/if}
					</div>

					<label for="horizontal-bars" class="flex items-center justify-between gap-4 border-t border-[var(--color-surface-border)] pt-4">
						<span class="text-sm font-medium text-[var(--color-surface-text)]">Show Horizontal Focus Lines</span>
						<input type="checkbox" id="horizontal-bars" checked={$readerSettings.speedReader.horizontalBars} onchange={(e) => updateSpeedReaderSetting('horizontalBars', e.currentTarget.checked)} class="settings-switch" />
					</label>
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
						<ChoiceChips
							label="Skip backward interval"
							columns={4}
							value={String($readerSettings.audio.skipBackward)}
							options={skipIntervalChoices}
							onchange={(value) => updateAudioSetting('skipBackward', Number(value))}
						/>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Skip Forward</div>
						<ChoiceChips
							label="Skip forward interval"
							columns={4}
							value={String($readerSettings.audio.skipForward)}
							options={skipIntervalChoices}
							onchange={(value) => updateAudioSetting('skipForward', Number(value))}
						/>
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
