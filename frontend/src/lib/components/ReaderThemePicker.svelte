<script lang="ts">
	import {
		addCustomTheme,
		generateId,
		removeCustomTheme,
		updateCustomTheme,
		type CustomTheme
	} from '$lib/stores/theme';
	import CustomThemeEditor from './CustomThemeEditor.svelte';
	import ThemePreviewSwatch from './ThemePreviewSwatch.svelte';

	export interface ReaderThemePreset {
		id: string;
		name: string;
		background: string;
		foreground: string;
	}

	let {
		presets,
		customThemes = [],
		selectedId,
		fallbackId = 'dark',
		onselect
	}: {
		presets: readonly ReaderThemePreset[];
		customThemes?: readonly CustomTheme[];
		selectedId: string;
		fallbackId?: string;
		onselect: (themeId: string) => void;
	} = $props();

	let editorOpen = $state(false);
	let editingTheme = $state<CustomTheme | null>(null);

	function openAddEditor() {
		editingTheme = null;
		editorOpen = true;
	}

	function openEditEditor(theme: CustomTheme) {
		editingTheme = theme;
		editorOpen = true;
	}

	function handleSave(theme: { id?: string; name: string; foreground: string; background: string }) {
		if (theme.id) {
			updateCustomTheme(theme.id, {
				name: theme.name,
				foreground: theme.foreground,
				background: theme.background
			});
			onselect(theme.id);
		} else {
			const id = `custom-${generateId()}`;
			addCustomTheme({
				id,
				name: theme.name,
				foreground: theme.foreground,
				background: theme.background
			});
			onselect(id);
		}
		editorOpen = false;
		editingTheme = null;
	}

	function handleDelete(theme: CustomTheme) {
		removeCustomTheme(theme.id);
		if (selectedId === theme.id) {
			onselect(fallbackId);
		}
	}
</script>

<div class="reader-theme-grid">
	{#each presets as theme (theme.id)}
		<button
			type="button"
			class="reader-theme-tile"
			class:active={selectedId === theme.id}
			aria-pressed={selectedId === theme.id}
			onclick={() => onselect(theme.id)}
		>
			<ThemePreviewSwatch background={theme.background} foreground={theme.foreground} sizeClass="h-7 w-7" />
			<span class="reader-theme-name">{theme.name}</span>
		</button>
	{/each}

	{#each customThemes as theme (theme.id)}
		<div class="reader-theme-custom-wrap">
			<button
				type="button"
				class="reader-theme-tile"
				class:active={selectedId === theme.id}
				aria-pressed={selectedId === theme.id}
				onclick={() => onselect(theme.id)}
			>
				<ThemePreviewSwatch background={theme.background} foreground={theme.foreground} sizeClass="h-7 w-7" />
				<span class="reader-theme-name">{theme.name}</span>
			</button>
			<div class="reader-theme-actions">
				<button
					type="button"
					class="reader-theme-action-btn"
					onclick={() => openEditEditor(theme)}
					aria-label="Edit {theme.name}"
					title="Edit theme"
				>
					✎
				</button>
				<button
					type="button"
					class="reader-theme-action-btn danger"
					onclick={() => handleDelete(theme)}
					aria-label="Remove {theme.name}"
					title="Remove theme"
				>
					×
				</button>
			</div>
		</div>
	{/each}

	<button type="button" class="reader-theme-tile reader-theme-add" onclick={openAddEditor}>
		<span class="reader-theme-add-icon" aria-hidden="true">+</span>
		<span class="reader-theme-name">Add Theme</span>
	</button>
</div>

<CustomThemeEditor
	open={editorOpen}
	{editingTheme}
	onCancel={() => {
		editorOpen = false;
		editingTheme = null;
	}}
	onSave={handleSave}
/>

<style>
	.reader-theme-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 8px;
	}

	.reader-theme-custom-wrap {
		position: relative;
		min-width: 0;
	}

	.reader-theme-tile {
		width: 100%;
		min-height: 68px;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 5px;
		padding: 8px 6px;
		border: 1px solid var(--color-surface-border);
		border-radius: 8px;
		background: transparent;
		color: var(--color-surface-text);
		cursor: pointer;
		transition: border-color 140ms ease, background-color 140ms ease, color 140ms ease;
	}

	.reader-theme-tile:hover {
		border-color: color-mix(in srgb, var(--color-primary-500) 65%, var(--color-surface-border));
		background: color-mix(in srgb, var(--color-primary-500) 6%, transparent);
	}

	.reader-theme-tile.active {
		border-color: var(--color-primary-500);
		background: color-mix(in srgb, var(--color-primary-500) 14%, transparent);
		color: var(--color-primary-300);
	}

	.reader-theme-tile:focus-visible {
		outline: 2px solid var(--color-primary-500);
		outline-offset: 2px;
	}

	.reader-theme-name {
		max-width: 100%;
		font-size: 11.5px;
		font-weight: 500;
		line-height: 1.2;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.reader-theme-add {
		border-style: dashed;
		color: var(--color-surface-text-muted);
	}

	.reader-theme-add:hover {
		color: var(--color-surface-text);
	}

	.reader-theme-add-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border-radius: 999px;
		border: 1px solid var(--color-surface-border);
		font-size: 16px;
		line-height: 1;
	}

	.reader-theme-actions {
		position: absolute;
		top: 4px;
		right: 4px;
		display: flex;
		gap: 2px;
		opacity: 0;
		transition: opacity 140ms ease;
	}

	.reader-theme-custom-wrap:hover .reader-theme-actions,
	.reader-theme-custom-wrap:focus-within .reader-theme-actions {
		opacity: 1;
	}

	@media (hover: none) {
		.reader-theme-actions {
			opacity: 0.9;
		}
	}

	.reader-theme-action-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 20px;
		height: 20px;
		border: 1px solid var(--color-surface-border);
		border-radius: 999px;
		background: var(--color-surface-base);
		color: var(--color-surface-text-muted);
		font-size: 11px;
		line-height: 1;
		cursor: pointer;
		transition: border-color 140ms ease, color 140ms ease, background-color 140ms ease;
	}

	.reader-theme-action-btn:hover {
		border-color: var(--color-primary-500);
		color: var(--color-surface-text);
	}

	.reader-theme-action-btn.danger:hover {
		border-color: rgba(248, 113, 113, 0.55);
		background: rgba(127, 29, 29, 0.85);
		color: #fecaca;
	}

	@media (prefers-reduced-motion: reduce) {
		.reader-theme-tile,
		.reader-theme-actions,
		.reader-theme-action-btn {
			transition: none;
		}
	}
</style>
