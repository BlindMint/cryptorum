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
		selectCustomTheme,
		generateId,
		type CustomTheme
	} from '$lib/stores/theme';
	import { readerSettings } from '$lib/stores/readerSettings';
	import ThemePreviewSwatch from './ThemePreviewSwatch.svelte';
	import CustomThemeEditor from './CustomThemeEditor.svelte';

	let {
		mobileMenu = false,
		panelOnly = false,
		onClose
	} = $props<{
		mobileMenu?: boolean;
		panelOnly?: boolean;
		onClose?: () => void;
	}>();

	let showDropdown = $state(false);
	let showCustomThemeEditor = $state(false);
	let editingTheme = $state<CustomTheme | null>(null);

	function selectPrimary(primary: string) {
		currentTheme.update((t) => ({ ...t, primary }));
	}

	function selectSurface(surface: string) {
		currentTheme.update((t) => ({ ...t, surface }));
	}

	function clickOutside(node: HTMLElement, callback: () => void) {
		const handleClick = (event: MouseEvent) => {
			if (node && !node.contains(event.target as Node) && !event.defaultPrevented) {
				callback();
			}
		};

		document.addEventListener('click', handleClick, { capture: true });

		return {
			destroy() {
				document.removeEventListener('click', handleClick, { capture: true });
			}
		};
	}

	function handleButtonClick(event: MouseEvent) {
		event.stopPropagation();
	}

	function closeDropdown() {
		showDropdown = false;
		showCustomThemeEditor = false;
		onClose?.();
	}

	function ignoreOutsideClick() {
		// The parent mobile actions panel owns outside-tap dismissal in inline mode.
	}

	function openAddCustomTheme() {
		editingTheme = null;
		showCustomThemeEditor = true;
	}

	function openEditCustomTheme(event: MouseEvent, theme: CustomTheme) {
		event.stopPropagation();
		editingTheme = theme;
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
		}
		showCustomThemeEditor = false;
		editingTheme = null;
	}

	function deleteCustomTheme(event: MouseEvent, id: string) {
		event.stopPropagation();
		removeCustomTheme(id);
	}

	function selectReaderCustomTheme(themeId: string) {
		selectCustomTheme(themeId);
		readerSettings.updateReaderTheme(themeId);
	}

	$effect(() => {
		if (panelOnly) {
			showDropdown = true;
		}
	});
</script>

<div class="relative">
	{#if !panelOnly}
		<button
			type="button"
			onclick={() => (showDropdown = !showDropdown)}
			class={`rounded-md text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)] transition-colors ${mobileMenu ? 'flex w-full items-center justify-between gap-3 px-0 py-0' : 'p-2'}`}
			aria-label="Change theme"
			title="Theme"
		>
			{#if mobileMenu}
				<span class="flex items-center gap-3">
					<svg class="h-5 w-5" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" d="M12 3a9 9 0 00-9 9c0 4.97 4.03 9 9 9 1.1 0 2-.9 2-2 0-.5-.2-.96-.5-1.31a1.97 1.97 0 011.5-3.27h1.5A4.5 4.5 0 0021 10.5C21 6.36 16.97 3 12 3z" />
						<circle cx="7.5" cy="11.5" r="1" fill="currentColor" stroke="none" />
						<circle cx="10.5" cy="7.5" r="1" fill="currentColor" stroke="none" />
						<circle cx="15" cy="7.5" r="1" fill="currentColor" stroke="none" />
						<circle cx="17" cy="11" r="1" fill="currentColor" stroke="none" />
					</svg>
					<span class="text-sm font-medium text-[var(--color-surface-text)]">Theme</span>
				</span>
			{:else}
				<svg class="h-5 w-5" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" d="M12 3a9 9 0 00-9 9c0 4.97 4.03 9 9 9 1.1 0 2-.9 2-2 0-.5-.2-.96-.5-1.31a1.97 1.97 0 011.5-3.27h1.5A4.5 4.5 0 0021 10.5C21 6.36 16.97 3 12 3z" />
					<circle cx="7.5" cy="11.5" r="1" fill="currentColor" stroke="none" />
					<circle cx="10.5" cy="7.5" r="1" fill="currentColor" stroke="none" />
					<circle cx="15" cy="7.5" r="1" fill="currentColor" stroke="none" />
					<circle cx="17" cy="11" r="1" fill="currentColor" stroke="none" />
				</svg>
			{/if}
		</button>
	{/if}

	{#if showDropdown}
		<div
			class={panelOnly
				? 'w-full p-4'
				: mobileMenu
					? 'floating-surface fixed left-3 right-3 top-[calc(var(--app-topbar-height)+0.75rem)] max-h-[calc(100dvh-var(--app-topbar-height)-1.5rem)] overflow-y-auto border rounded-lg z-[95] p-4'
					: 'floating-surface absolute right-0 top-full mt-2 w-96 border rounded-lg z-50 p-4'}
			use:clickOutside={panelOnly ? ignoreOutsideClick : closeDropdown}
		>
			<div class="space-y-4">
				{#if showCustomThemeEditor}
					<CustomThemeEditor
						inline={true}
						{editingTheme}
						onCancel={() => {
							showCustomThemeEditor = false;
							editingTheme = null;
						}}
						onSave={handleSaveCustomTheme}
					/>
				{:else}
					<div>
						<div class="mb-3 flex items-center justify-between">
							<div class="text-xs font-medium uppercase tracking-wider text-[var(--color-surface-text-muted)]">Primary</div>
							<div class="flex items-center gap-2">
								<a href="/settings?tab=appearance" onclick={closeDropdown} class="text-xs text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]">Appearance</a>
								<button
									type="button"
									onclick={resetPrimaryToDefault}
									class="inline-flex h-5 w-5 items-center justify-center rounded text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]"
									title="Reset primary color"
									aria-label="Reset primary color to default"
								>
									<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 12a8 8 0 1 1-2.343-5.657"></path>
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 4v4h-4"></path>
									</svg>
								</button>
							</div>
						</div>
						<div class="grid grid-cols-10 gap-2">
							{#each primaryColors as color}
								<button
									type="button"
									onclick={(e) => {
										handleButtonClick(e);
										selectPrimary(color);
									}}
									style="background-color: {PRIMARY_SWATCH_HEX[color] || '#888'};"
									class="h-6 w-6 rounded-full border border-[var(--color-surface-border)] transition-all hover:scale-110 {$currentTheme.primary === color ? 'ring-2 ring-[var(--color-surface-text)]' : ''}"
									aria-label={`Select ${color} primary color`}
									title={color}
								></button>
							{/each}
						</div>
					</div>

					<div>
						<div class="mb-3 flex items-center justify-between">
							<div class="text-xs font-medium uppercase tracking-wider text-[var(--color-surface-text-muted)]">Surface</div>
							<button
								type="button"
								onclick={resetSurfaceToDefault}
								class="inline-flex h-5 w-5 items-center justify-center rounded text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)]"
								title="Reset surface color"
								aria-label="Reset surface color to default"
							>
								<svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 12a8 8 0 1 1-2.343-5.657"></path>
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20 4v4h-4"></path>
								</svg>
							</button>
						</div>
						<div class="grid grid-cols-6 gap-2">
							{#each surfaceColors as color}
								<button
									type="button"
									onclick={(e) => {
										handleButtonClick(e);
										selectSurface(color);
									}}
									style="background-color: {SURFACE_SWATCH_HEX[color] || '#1e293b'};"
									class="h-8 w-8 rounded-lg border border-[var(--color-surface-border)] transition-all hover:scale-105 {$currentTheme.surface === color ? 'ring-2 ring-[var(--color-surface-text)]' : ''}"
									aria-label={`Select ${color} surface`}
									title={color}
								></button>
							{/each}
						</div>
					</div>

					<div class="border-t border-[var(--color-surface-border)] pt-3">
						<div class="mb-2 flex items-center justify-between">
							<div class="text-xs font-medium uppercase tracking-wider text-[var(--color-surface-text-muted)]">Custom Reader Themes</div>
							<button
								type="button"
								onclick={openAddCustomTheme}
								class="text-xs font-medium text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]"
							>
								+ Add
							</button>
						</div>
						{#if $currentTheme.appearance.customThemes && $currentTheme.appearance.customThemes.length > 0}
							<div class="grid grid-cols-2 gap-2">
								{#each $currentTheme.appearance.customThemes as theme (theme.id)}
									{@const isSelected = $readerSettings.readerTheme === theme.id}
									<div class="group relative">
										<button
											type="button"
											onclick={() => selectReaderCustomTheme(theme.id)}
											class="flex w-full items-center gap-2 rounded-lg border-2 p-2 transition-all {isSelected ? 'border-[var(--color-primary-500)] bg-[var(--color-primary-500)]/10' : 'border-[var(--color-surface-border)] hover:border-[var(--color-surface-500)]'}"
										>
											<ThemePreviewSwatch background={theme.background} foreground={theme.foreground} />
											<div class="min-w-0 flex-1 text-left">
												<div class="truncate text-sm text-[var(--color-surface-text)]">{theme.name}</div>
											</div>
										</button>
										<div class="absolute right-1 top-1 flex gap-1 opacity-0 transition-opacity group-hover:opacity-100">
											<button
												type="button"
												onclick={(e) => openEditCustomTheme(e, theme)}
												aria-label={`Edit ${theme.name} theme`}
												class="rounded bg-[var(--color-surface-700)] p-1 text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-600)]"
											>
												<svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"></path>
												</svg>
											</button>
											<button
												type="button"
												onclick={(e) => deleteCustomTheme(e, theme.id)}
												aria-label={`Delete ${theme.name} theme`}
												class="rounded bg-red-500/20 p-1 text-red-400 hover:bg-red-500/40"
											>
												<svg class="h-3 w-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
												</svg>
											</button>
										</div>
									</div>
								{/each}
							</div>
						{:else}
							<p class="text-xs text-[var(--color-surface-text-muted)]">No custom reader themes yet.</p>
						{/if}
					</div>
				{/if}
			</div>
		</div>
	{/if}
</div>
