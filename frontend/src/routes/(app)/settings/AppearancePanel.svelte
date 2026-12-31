<script lang="ts">
	import {
		currentTheme,
		primaryColors,
		surfaceColors,
		PRIMARY_SWATCH_HEX,
		SURFACE_SWATCH_HEX,
		addCustomTheme,
		updateCustomTheme,
		removeCustomTheme,
		resetPrimaryToDefault,
		resetSurfaceToDefault,
		generateId,
		updateGlowEnabled,
		updateGlowAutoMode,
		updateGlowColor,
		updateGlowIntensity,
		updateBgImageEnabled,
		updateBgImageTransparency,
		updateBgImageDisplay,
		updateSelectedBgImage,
		addBackgroundImage,
		removeBackgroundImage,
		type BackgroundImageDisplay,
		type CustomTheme
	} from '$lib/stores/theme';
	import ThemePreviewSwatch from '$lib/components/ThemePreviewSwatch.svelte';
	import CustomThemeEditor from '$lib/components/CustomThemeEditor.svelte';

	const bgImageDisplayOptions: Array<{ id: BackgroundImageDisplay; label: string; description: string }> = [
		{ id: 'fill', label: 'Fill', description: 'Cover the whole screen' },
		{ id: 'fit', label: 'Fit', description: 'Show the whole image' },
		{ id: 'center', label: 'Center', description: 'Natural size, centered' },
		{ id: 'stretch', label: 'Stretch', description: 'Stretch to viewport' },
		{ id: 'tile', label: 'Tile', description: 'Repeat the image' }
	];

	let showCustomThemeEditor = $state(false);
	let editingCustomTheme = $state<CustomTheme | null>(null);
	let showRemoveBgModal = $state(false);
	let bgToRemove = $state<number | null>(null);

	function handleFileUpload(event: Event) {
		const input = event.target as HTMLInputElement;
		if (input.files && input.files[0]) {
			const file = input.files[0];
			const reader = new FileReader();
			reader.onload = (e) => {
				if (e.target?.result) {
					addBackgroundImage(e.target.result as string);
				}
			};
			reader.readAsDataURL(file);
		}
	}

	function doRemoveBg() {
		if (bgToRemove !== null) {
			removeBackgroundImage(bgToRemove);
			bgToRemove = null;
		}
		showRemoveBgModal = false;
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
			addCustomTheme({
				id: generateId(),
				name: saved.name,
				foreground: saved.foreground,
				background: saved.background
			});
		}
		showCustomThemeEditor = false;
		editingCustomTheme = null;
	}
</script>

<div class="space-y-6">
	<!-- Colors Section -->
	<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex items-center gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
			<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
				<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 21a4 4 0 01-4-4V5a2 2 0 012-2h4a2 2 0 012 2v12a4 4 0 01-4 4zm0 0h12a2 2 0 002-2v-4a2 2 0 00-2-2h-2.343M11 7.343l1.657-1.657a2 2 0 012.828 0l2.829 2.829a2 2 0 010 2.828l-8.486 8.485M7 17h.01"></path>
				</svg>
			</div>
			<div class="min-w-0 space-y-0.5">
				<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Colors</h2>
				<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Choose the primary and surface colors used throughout the app.</p>
			</div>
		</div>
		<div class="p-5">
			<!-- Primary Color -->
			<div class="mb-6">
				<div class="mb-3 flex items-center justify-between">
					<div class="text-sm font-medium text-[var(--color-surface-text-muted)]">Primary Color</div>
					<button
						type="button"
						onclick={resetPrimaryToDefault}
						class="inline-flex h-5 w-5 items-center justify-center rounded text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]"
						title="Reset to default colors"
						aria-label="Reset primary color to default"
					>
						<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 12a8 8 0 1 1-2.343-5.657"></path>
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 4v4h-4"></path>
						</svg>
					</button>
				</div>
				<div class="flex flex-wrap gap-2">
					{#each primaryColors as color}
						<button
							type="button"
							onclick={() => currentTheme.update((t) => ({ ...t, primary: color }))}
							class="h-8 w-8 rounded-full border-2 transition-all hover:scale-110 {$currentTheme.primary === color ? 'border-white ring-2 ring-[var(--color-primary-500)]' : 'border-[var(--color-surface-border)]'}"
							style="background-color: {PRIMARY_SWATCH_HEX[color] || '#888'};"
							title={color}
							aria-label="Select {color} primary color"
						></button>
					{/each}
				</div>
			</div>

			<!-- Surface Color -->
			<div>
				<div class="mb-3 flex items-center justify-between">
					<div class="text-sm font-medium text-[var(--color-surface-text-muted)]">Surface Color</div>
					<button
						type="button"
						onclick={resetSurfaceToDefault}
						class="inline-flex h-5 w-5 items-center justify-center rounded text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]"
						title="Reset to default colors"
						aria-label="Reset surface color to default"
					>
						<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 12a8 8 0 1 1-2.343-5.657"></path>
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 4v4h-4"></path>
						</svg>
					</button>
				</div>
				<div class="flex flex-wrap gap-2">
					{#each surfaceColors as color}
						<button
							type="button"
							onclick={() => currentTheme.update((t) => ({ ...t, surface: color }))}
							class="h-10 w-10 rounded-lg border-2 transition-all hover:scale-105 {$currentTheme.surface === color ? 'border-white ring-2 ring-[var(--color-primary-500)]' : 'border-[var(--color-surface-border)]'}"
							style="background-color: {SURFACE_SWATCH_HEX[color] || '#1e293b'};"
							title={color}
							aria-label="Select {color} surface color"
						></button>
					{/each}
				</div>
			</div>
		</div>
	</div>

	<!-- Top Glow Section -->
	<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex items-center justify-between gap-4 px-5 py-3.5 {$currentTheme.appearance.glowEnabled ? 'border-b border-[var(--color-surface-border)]' : ''}">
			<div class="flex min-w-0 items-center gap-3">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 3v1m0 16v1m9-9h-1M4 12H3m15.364-6.364-.707.707M6.343 17.657l-.707.707m12.728 0-.707-.707M6.343 6.343l-.707-.707M16 12a4 4 0 11-8 0 4 4 0 018 0z"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Top Glow</h2>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Add a subtle accent glow across the top of the app.</p>
				</div>
			</div>
			<input
				type="checkbox"
				checked={$currentTheme.appearance.glowEnabled}
				onchange={(event) => updateGlowEnabled(event.currentTarget.checked)}
				class="settings-switch"
				aria-label={$currentTheme.appearance.glowEnabled ? 'Disable top glow' : 'Enable top glow'}
				title={$currentTheme.appearance.glowEnabled ? 'Disable top glow' : 'Enable top glow'}
			/>
		</div>
		{#if $currentTheme.appearance.glowEnabled}
			<div class="space-y-4 p-5">
				<label for="glowAutoMode" class="settings-toggle-row settings-toggle-row-description">
					<span>
						<span class="block text-sm font-medium text-[var(--color-surface-text)]">Automatic</span>
						<span class="mt-0.5 block text-xs leading-5 text-[var(--color-surface-text-muted)]">Match the glow to the primary color.</span>
					</span>
					<input type="checkbox" id="glowAutoMode" checked={$currentTheme.appearance.glowAutoMode} onchange={(e) => updateGlowAutoMode(e.currentTarget.checked)} class="settings-switch" />
				</label>

				{#if !$currentTheme.appearance.glowAutoMode}
					<div>
						<div class="mb-2 text-sm font-medium text-[var(--color-surface-text-muted)]">Custom Glow Color</div>
						<div class="flex items-center space-x-3">
							<input
								type="color"
								value={$currentTheme.appearance.glowColor}
								oninput={(e) => updateGlowColor(e.currentTarget.value)}
								class="h-10 w-10 cursor-pointer rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)]"
							/>
							<input
								type="text"
								value={$currentTheme.appearance.glowColor}
								oninput={(e) => updateGlowColor(e.currentTarget.value)}
								class="flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)]"
								placeholder="#f97316"
							/>
						</div>
					</div>
				{/if}

				<div>
					<div class="mb-2 flex items-center justify-between">
						<div class="text-sm font-medium text-[var(--color-surface-text-muted)]">Intensity</div>
						<div class="text-sm tabular-nums text-[var(--color-surface-text)]">{$currentTheme.appearance.glowIntensity}%</div>
					</div>
					<input
						type="range"
						min="0"
						max="100"
						value={$currentTheme.appearance.glowIntensity}
						oninput={(e) => updateGlowIntensity(parseInt(e.currentTarget.value))}
						class="h-2 w-full cursor-pointer appearance-none rounded-lg"
					/>
				</div>
			</div>
		{/if}
	</div>

	<!-- Background Image Section -->
	<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex items-center justify-between gap-4 px-5 py-3.5 {$currentTheme.appearance.bgImageEnabled ? 'border-b border-[var(--color-surface-border)]' : ''}">
			<div class="flex min-w-0 items-center gap-3">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2 1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Background Image</h2>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Display a custom image behind the app interface.</p>
				</div>
			</div>
			<input
				type="checkbox"
				checked={$currentTheme.appearance.bgImageEnabled}
				onchange={(event) => updateBgImageEnabled(event.currentTarget.checked)}
				class="settings-switch"
				aria-label={$currentTheme.appearance.bgImageEnabled ? 'Disable background image' : 'Enable background image'}
				title={$currentTheme.appearance.bgImageEnabled ? 'Disable background image' : 'Enable background image'}
			/>
		</div>
		{#if $currentTheme.appearance.bgImageEnabled}
			<div class="space-y-4 p-5">
				<div>
					<div class="mb-2 text-sm font-medium text-[var(--color-surface-text-muted)]">Display</div>
					<div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
						{#each bgImageDisplayOptions as option}
							<button
								type="button"
								onclick={() => updateBgImageDisplay(option.id)}
								class="rounded-lg border px-3 py-2 text-left transition-colors {$currentTheme.appearance.bgImageDisplay === option.id ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10 text-[var(--color-surface-text)]' : 'border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text)] hover:border-[var(--color-surface-500)] hover:bg-[var(--color-surface-overlay)]'}"
								title={option.description}
							>
								<span class="block text-sm font-medium">{option.label}</span>
								<span class="block text-xs text-[var(--color-surface-text-muted)]">{option.description}</span>
							</button>
						{/each}
					</div>
				</div>

				<div>
					<div class="mb-2 flex items-center justify-between">
						<div class="text-sm font-medium text-[var(--color-surface-text-muted)]">Opacity</div>
						<div class="text-sm tabular-nums text-[var(--color-surface-text)]">{$currentTheme.appearance.bgImageTransparency}%</div>
					</div>
					<input
						type="range"
						min="0"
						max="100"
						value={$currentTheme.appearance.bgImageTransparency}
						oninput={(e) => updateBgImageTransparency(parseInt(e.currentTarget.value))}
						class="h-2 w-full cursor-pointer appearance-none rounded-lg"
					/>
					<div class="mt-1 flex justify-between text-xs text-[var(--color-surface-text-muted)]">
						<span>0% (Hidden)</span>
						<span>100% (Fully visible)</span>
					</div>
				</div>

				<div class="grid grid-cols-2 gap-3 sm:grid-cols-4 md:grid-cols-6">
					{#each $currentTheme.appearance.backgroundImages as img, index}
						{@const isSelected = $currentTheme.appearance.selectedBgImageIndex === index}
						<div class="group relative aspect-video cursor-pointer overflow-hidden rounded-lg bg-[var(--color-surface-base)] transition-all duration-200 {isSelected ? 'ring-2 ring-[var(--color-primary-500)]' : 'hover:scale-105 hover:ring-2 hover:ring-[var(--color-surface-500)]'}">
							<img src={img} alt="Background {index + 1}" class="pointer-events-none h-full w-full object-cover" />
							{#if isSelected}
								<div class="absolute bottom-1 left-1 right-1 rounded bg-[var(--color-primary-500)] px-2 py-0.5 text-center text-xs text-white">
									Selected
								</div>
							{/if}
							<button
								type="button"
								onclick={(e) => { e.stopPropagation(); bgToRemove = index; showRemoveBgModal = true; }}
								class="absolute right-1 top-1 z-10 flex h-6 w-6 items-center justify-center rounded-full bg-red-500 opacity-0 transition-opacity hover:bg-red-600 group-hover:opacity-100"
								title="Remove background"
								aria-label="Remove background {index + 1}"
							>
								<svg class="pointer-events-none h-3.5 w-3.5 text-white" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
								</svg>
							</button>
							<button
								type="button"
								onclick={() => updateSelectedBgImage(index)}
								class="absolute inset-0 z-[5] cursor-pointer"
								title="Select background"
								aria-label="Select background {index + 1}"
							></button>
						</div>
					{/each}

					<label class="flex aspect-video cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border-2 border-dashed border-[var(--color-surface-border)] bg-[var(--color-surface-base)] text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:text-[var(--color-surface-text)]">
						<svg class="h-6 w-6" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4"></path>
						</svg>
						<span class="text-xs">Upload</span>
						<input type="file" accept="image/*" onchange={handleFileUpload} class="hidden" />
					</label>
				</div>
			</div>
		{/if}
	</div>

	<!-- Custom Reader Themes -->
	<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
			<div class="flex min-w-0 items-center gap-3">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Custom Reader Themes</h2>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Define text and background palettes for eBook and Speed Reader.</p>
				</div>
			</div>
			<button
				type="button"
				onclick={openAddCustomTheme}
				class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-[var(--color-surface-border)] px-3 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)]"
			>
				<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6v6m0 0v6m0-6h6m-6 0H6"></path>
				</svg>
				<span>Add Theme</span>
			</button>
		</div>
		<div class="p-5">
			{#if $currentTheme.appearance.customThemes?.length}
				<div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 md:grid-cols-3">
					{#each $currentTheme.appearance.customThemes as theme (theme.id)}
						<div class="flex items-center justify-between gap-2 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2.5">
							<div class="flex min-w-0 items-center gap-2.5">
								<ThemePreviewSwatch background={theme.background} foreground={theme.foreground} sizeClass="h-7 w-7 flex-shrink-0" />
								<div class="min-w-0">
									<div class="truncate text-sm font-medium text-[var(--color-surface-text)]">{theme.name}</div>
									<div class="truncate font-mono text-[11px] text-[var(--color-surface-text-muted)]">{theme.background} / {theme.foreground}</div>
								</div>
							</div>
							<div class="flex flex-shrink-0 items-center gap-1">
								<button
									type="button"
									onclick={() => openEditCustomTheme(theme)}
									class="rounded-md p-1.5 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]"
									title="Edit theme"
									aria-label="Edit {theme.name}"
								>
									<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"></path>
									</svg>
								</button>
								<button
									type="button"
									onclick={() => removeCustomTheme(theme.id)}
									class="rounded-md p-1.5 text-red-400 transition-colors hover:bg-red-500/10 hover:text-red-300"
									title="Delete theme"
									aria-label="Delete {theme.name}"
								>
									<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
									</svg>
								</button>
							</div>
						</div>
					{/each}
				</div>
			{:else}
				<p class="text-sm text-[var(--color-surface-text-muted)]">No custom reader themes created yet.</p>
			{/if}
		</div>
	</div>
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

{#if showRemoveBgModal}
	<div class="fixed inset-0 z-[100] flex items-center justify-center bg-black/50 p-4" role="dialog" aria-modal="true" tabindex="-1">
		<div class="w-full max-w-sm rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
			<div class="p-5">
				<h3 class="mb-2 text-lg font-semibold text-[var(--color-surface-text)]">Remove Background</h3>
				<p class="mb-6 text-[var(--color-surface-text-muted)]">Are you sure you want to remove this background image?</p>
				<div class="flex justify-end space-x-3">
					<button
						type="button"
						onclick={() => (showRemoveBgModal = false)}
						class="rounded-lg px-4 py-2 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
					>
						Cancel
					</button>
					<button
						type="button"
						onclick={doRemoveBg}
						class="rounded-lg bg-red-500 px-4 py-2 font-medium text-white transition-colors hover:bg-red-600"
					>
						Remove
					</button>
				</div>
			</div>
		</div>
	</div>
{/if}
