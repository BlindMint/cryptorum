<script lang="ts">
	import type { CustomTheme } from '$lib/stores/theme';
	import {
		isValidThemeColor,
		normalizeHexColor,
		parseColorInput,
		resolvePreviewColor,
		rgbComponentsToString,
		rgbStringToHex
	} from '$lib/utils/color-input';
	import ThemePreviewSwatch from './ThemePreviewSwatch.svelte';

	let {
		open = false,
		inline = false,
		editingTheme = null,
		onCancel,
		onSave
	} = $props<{
		open?: boolean;
		inline?: boolean;
		editingTheme?: CustomTheme | null;
		onCancel: () => void;
		onSave: (theme: { id?: string; name: string; foreground: string; background: string }) => void;
	}>();

	let name = $state('');
	let fg = $state('#ffffff');
	let fgHexInput = $state('#ffffff');
	let fgRgb = $state('rgb(255, 255, 255)');
	let bg = $state('#111111');
	let bgHexInput = $state('#111111');
	let bgRgb = $state('rgb(17, 17, 17)');

	$effect(() => {
		if (!open && !inline) return;
		if (editingTheme) {
			name = editingTheme.name;
			fg = editingTheme.foreground;
			fgHexInput = editingTheme.foreground;
			fgRgb = rgbComponentsToString(editingTheme.foreground);
			bg = editingTheme.background;
			bgHexInput = editingTheme.background;
			bgRgb = rgbComponentsToString(editingTheme.background);
		} else {
			name = '';
			fg = '#ffffff';
			fgHexInput = '#ffffff';
			fgRgb = 'rgb(255, 255, 255)';
			bg = '#111111';
			bgHexInput = '#111111';
			bgRgb = 'rgb(17, 17, 17)';
		}
	});

	function setForegroundFromHex(value: string) {
		fgHexInput = value;
		const normalized = normalizeHexColor(value);
		if (normalized) {
			fg = normalized;
			fgHexInput = normalized;
			fgRgb = rgbComponentsToString(normalized);
		}
	}

	function setForegroundFromRgb(value: string) {
		fgRgb = value;
		const normalized = rgbStringToHex(value);
		if (normalized) {
			fg = normalized;
			fgHexInput = normalized;
			fgRgb = rgbComponentsToString(normalized);
		}
	}

	function setBackgroundFromHex(value: string) {
		bgHexInput = value;
		const normalized = normalizeHexColor(value);
		if (normalized) {
			bg = normalized;
			bgHexInput = normalized;
			bgRgb = rgbComponentsToString(normalized);
		}
	}

	function setBackgroundFromRgb(value: string) {
		bgRgb = value;
		const normalized = rgbStringToHex(value);
		if (normalized) {
			bg = normalized;
			bgHexInput = normalized;
			bgRgb = rgbComponentsToString(normalized);
		}
	}

	let canSave = $derived(
		name.trim().length > 0 &&
		isValidThemeColor(fgHexInput) &&
		isValidThemeColor(fgRgb) &&
		isValidThemeColor(bgHexInput) &&
		isValidThemeColor(bgRgb)
	);

	function portalToBody(node: HTMLElement) {
		document.body.appendChild(node);
		return {
			destroy() {
				node.remove();
			}
		};
	}

	function handleSubmit(event?: Event) {
		event?.preventDefault();
		if (!canSave) return;
		const foreground = parseColorInput(fg);
		const background = parseColorInput(bg);
		if (!foreground || !background) return;
		onSave({
			id: editingTheme?.id,
			name: name.trim(),
			foreground,
			background
		});
	}
</script>

{#if inline}
	<form class="space-y-3" onsubmit={handleSubmit}>
		<div class="flex items-center justify-between">
			<h4 class="text-sm font-medium text-[var(--color-surface-text)]">
				{editingTheme ? 'Edit Custom Theme' : 'Add Custom Theme'}
			</h4>
			<button
				type="button"
				onclick={onCancel}
				aria-label="Close custom theme editor"
				class="text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]"
			>
				<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
				</svg>
			</button>
		</div>
		<div>
			<div class="mb-1 block text-xs text-[var(--color-surface-text-muted)]">Theme Name</div>
			<input
				type="text"
				bind:value={name}
				placeholder="My Theme"
				class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
			/>
		</div>
		<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
			<div>
				<div class="mb-2 block text-xs text-[var(--color-surface-text-muted)]">Text Color</div>
				<div class="flex items-start gap-2.5">
					<label
						class="relative flex h-10 w-10 flex-shrink-0 items-center justify-center overflow-hidden rounded-full border border-[var(--color-surface-border)] shadow-inner"
						style="background-color: {resolvePreviewColor(fg, '#ffffff')};"
					>
						<input
							type="color"
							value={resolvePreviewColor(fg, '#ffffff')}
							oninput={(e) => setForegroundFromHex(e.currentTarget.value)}
							class="absolute inset-0 h-full w-full cursor-pointer opacity-0"
							aria-label="Pick text color"
						/>
					</label>
					<div class="min-w-0 flex-1 space-y-1.5">
						<input
							type="text"
							value={fgHexInput}
							oninput={(e) => setForegroundFromHex(e.currentTarget.value)}
							placeholder="#ffffff"
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)]"
						/>
						<input
							type="text"
							value={fgRgb}
							oninput={(e) => setForegroundFromRgb(e.currentTarget.value)}
							placeholder="rgb(255, 255, 255)"
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)]"
						/>
					</div>
				</div>
			</div>
			<div>
				<div class="mb-2 block text-xs text-[var(--color-surface-text-muted)]">Background Color</div>
				<div class="flex items-start gap-2.5">
					<label
						class="relative flex h-10 w-10 flex-shrink-0 items-center justify-center overflow-hidden rounded-full border border-[var(--color-surface-border)] shadow-inner"
						style="background-color: {resolvePreviewColor(bg, '#111111')};"
					>
						<input
							type="color"
							value={resolvePreviewColor(bg, '#111111')}
							oninput={(e) => setBackgroundFromHex(e.currentTarget.value)}
							class="absolute inset-0 h-full w-full cursor-pointer opacity-0"
							aria-label="Pick background color"
						/>
					</label>
					<div class="min-w-0 flex-1 space-y-1.5">
						<input
							type="text"
							value={bgHexInput}
							oninput={(e) => setBackgroundFromHex(e.currentTarget.value)}
							placeholder="#111111"
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)]"
						/>
						<input
							type="text"
							value={bgRgb}
							oninput={(e) => setBackgroundFromRgb(e.currentTarget.value)}
							placeholder="rgb(17, 17, 17)"
							class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1.5 font-mono text-xs text-[var(--color-surface-text)]"
						/>
					</div>
				</div>
			</div>
		</div>
		<div
			class="flex items-center gap-3 rounded-lg border border-[var(--color-surface-border)] px-3 py-2.5"
			style="background-color: {resolvePreviewColor(bg, '#111111')}; color: {resolvePreviewColor(fg, '#ffffff')};"
		>
			<ThemePreviewSwatch background={resolvePreviewColor(bg, '#111111')} foreground={resolvePreviewColor(fg, '#ffffff')} />
			<div class="min-w-0">
				<div class="truncate text-sm font-medium">{name || 'Theme Preview'}</div>
				<div class="font-mono text-[11px] opacity-80">{resolvePreviewColor(bg, '#111111')} / {resolvePreviewColor(fg, '#ffffff')}</div>
			</div>
		</div>
		<div class="flex justify-end gap-2">
			<button
				type="button"
				onclick={onCancel}
				class="rounded-lg bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] transition-colors hover:bg-[var(--color-surface-700)]"
			>
				Cancel
			</button>
			<button
				type="submit"
				disabled={!canSave}
				class="accent-action rounded-lg px-3 py-1.5 text-sm font-medium transition-colors"
			>
				{editingTheme ? 'Update' : 'Add'} Theme
			</button>
		</div>
	</form>
{:else if open}
	<div use:portalToBody data-custom-theme-editor="true" class="fixed inset-0 z-[10050] flex items-center justify-center p-4">
		<button
			type="button"
			class="absolute inset-0 bg-black/60"
			aria-label="Close custom theme modal"
			onclick={onCancel}
		></button>
		<form
			onsubmit={handleSubmit}
			class="relative z-10 w-full max-w-xl overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl"
		>
			<div class="border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<h3 class="text-lg font-semibold text-[var(--color-surface-text)]">
					{editingTheme ? 'Edit Custom Reader Theme' : 'Add Custom Reader Theme'}
				</h3>
			</div>
			<div class="space-y-4 p-5">
				<div>
					<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Theme Name</div>
					<input
						type="text"
						bind:value={name}
						placeholder="My Theme"
						class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] placeholder-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
					/>
				</div>
				<div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Text Color</div>
						<div class="flex items-start gap-3">
							<label
								class="relative flex h-12 w-12 flex-shrink-0 items-center justify-center overflow-hidden rounded-full border border-[var(--color-surface-border)] shadow-inner"
								style="background-color: {resolvePreviewColor(fg, '#ffffff')};"
							>
								<span class="absolute inset-0 ring-1 ring-inset ring-black/10"></span>
								<input
									type="color"
									value={resolvePreviewColor(fg, '#ffffff')}
									oninput={(e) => setForegroundFromHex(e.currentTarget.value)}
									class="absolute inset-0 h-full w-full cursor-pointer opacity-0"
									aria-label="Pick text color"
								/>
							</label>
							<div class="flex-1 space-y-2">
								<input
									type="text"
									value={fgHexInput}
									oninput={(e) => setForegroundFromHex(e.currentTarget.value)}
									placeholder="#ffffff"
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)]"
								/>
								<input
									type="text"
									value={fgRgb}
									oninput={(e) => setForegroundFromRgb(e.currentTarget.value)}
									placeholder="rgb(255, 255, 255)"
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)]"
								/>
							</div>
						</div>
					</div>
					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Background Color</div>
						<div class="flex items-start gap-3">
							<label
								class="relative flex h-12 w-12 flex-shrink-0 items-center justify-center overflow-hidden rounded-full border border-[var(--color-surface-border)] shadow-inner"
								style="background-color: {resolvePreviewColor(bg, '#111111')};"
							>
								<span class="absolute inset-0 ring-1 ring-inset ring-black/10"></span>
								<input
									type="color"
									value={resolvePreviewColor(bg, '#111111')}
									oninput={(e) => setBackgroundFromHex(e.currentTarget.value)}
									class="absolute inset-0 h-full w-full cursor-pointer opacity-0"
									aria-label="Pick background color"
								/>
							</label>
							<div class="flex-1 space-y-2">
								<input
									type="text"
									value={bgHexInput}
									oninput={(e) => setBackgroundFromHex(e.currentTarget.value)}
									placeholder="#111111"
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)]"
								/>
								<input
									type="text"
									value={bgRgb}
									oninput={(e) => setBackgroundFromRgb(e.currentTarget.value)}
									placeholder="rgb(17, 17, 17)"
									class="w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)]"
								/>
							</div>
						</div>
					</div>
				</div>
				<p class="text-xs text-[var(--color-surface-text-muted)]">
					Use HEX like <span class="font-mono">#ffffff</span> or RGB like <span class="font-mono">rgb(255, 255, 255)</span>.
				</p>
				<div
					class="flex items-center gap-3 rounded-lg border border-[var(--color-surface-border)] p-4"
					style="background-color: {resolvePreviewColor(bg, '#111111')}; color: {resolvePreviewColor(fg, '#ffffff')};"
				>
					<ThemePreviewSwatch background={resolvePreviewColor(bg, '#111111')} foreground={resolvePreviewColor(fg, '#ffffff')} />
					<div>
						<div class="font-medium">{name || 'Theme Preview'}</div>
						<div class="font-mono text-xs opacity-80">{resolvePreviewColor(bg, '#111111')} / {resolvePreviewColor(fg, '#ffffff')}</div>
					</div>
				</div>
			</div>
			<div class="flex justify-end space-x-3 border-t border-[var(--color-surface-border)] px-6 py-4">
				<button
					type="button"
					onclick={onCancel}
					class="rounded-lg px-4 py-2 text-[var(--color-surface-text-muted)] transition-colors hover:text-[var(--color-surface-text)]"
				>
					Cancel
				</button>
				<button
					type="submit"
					disabled={!canSave}
					class="accent-action rounded-lg px-4 py-2 font-medium transition-colors"
				>
					{editingTheme ? 'Update Theme' : 'Add Theme'}
				</button>
			</div>
		</form>
	</div>
{/if}
