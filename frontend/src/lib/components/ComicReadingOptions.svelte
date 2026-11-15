<script lang="ts">
	import type { CbxReaderSetting } from '$lib/stores/readerSettings';
	import ChoiceChips from './ChoiceChips.svelte';
	import ReaderSwitch from './ReaderSwitch.svelte';
	let { settings, onchange, onpreview, section = 'all' }: {
		settings: CbxReaderSetting;
		onchange: (key: keyof CbxReaderSetting, value: any) => void;
		onpreview?: () => void;
		section?: 'all' | 'reading' | 'display' | 'controls';
	} = $props();
	const controls: { key: keyof CbxReaderSetting; label: string }[] = [
		{ key: 'doubleTapZoom', label: 'Double-tap to zoom' },
		{ key: 'navigateToPan', label: 'Pan enlarged pages before turning' },
		{ key: 'animatePageTurns', label: 'Animate page turns' },
		{ key: 'showPageNumber', label: 'Show page number while controls are hidden' }
	];
</script>
<div class="comic-options">
	{#if section === 'all' || section === 'controls'}
		<div><span class="label">Tap layout</span>
			<ChoiceChips label="Tap layout" value={settings.tapLayout} options={[{id:'default',name:'Left / right'},{id:'edge',name:'Edges'},{id:'one-handed',name:'One-handed'},{id:'disabled',name:'Menu only'}]} onchange={(value) => onchange('tapLayout', value)} />
			{#if onpreview}<button type="button" class="preview" onclick={onpreview}>Show tap zones</button>{/if}
		</div>
		<div class="switches">{#each controls as { key, label }}<ReaderSwitch {label} checked={!!settings[key]} onchange={(value) => onchange(key, value)} />{/each}</div>
	{/if}
	{#if section === 'all' || section === 'display'}
		<div class="switches">
			<ReaderSwitch label="Grayscale images" checked={settings.grayscale} onchange={(value) => onchange('grayscale', value)} />
			<ReaderSwitch label="Invert image colors" checked={settings.invertColors} onchange={(value) => onchange('invertColors', value)} />
		</div>
	{/if}
	{#if section === 'all' || section === 'reading'}
		{#if settings.scrollMode === 'paginated'}
			<div class="switches">
				<ReaderSwitch label="Wide pages stand alone in spreads" checked={settings.widePagesAlone} onchange={(value) => onchange('widePagesAlone', value)} />
				<ReaderSwitch label="Use spreads automatically in landscape" checked={settings.landscapeSpreads} onchange={(value) => onchange('landscapeSpreads', value)} />
			</div>
		{:else}
			<label class="label">Page gap: {settings.stripGap}px (0 for gapless)
				<input type="range" min="0" max="40" step="2" value={settings.stripGap} oninput={(e) => onchange('stripGap',e.currentTarget.valueAsNumber)} />
			</label>
		{/if}
	{/if}
	{#if (section === 'all' || section === 'controls') && settings.scrollMode !== 'paginated'}
		<label class="label">Tap / key scroll step: {settings.stripStep}% of viewport
			<input type="range" min="25" max="90" step="5" value={settings.stripStep} oninput={(e) => onchange('stripStep',e.currentTarget.valueAsNumber)} />
		</label>
	{/if}
</div>
<style>
	.comic-options { display: grid; gap: 16px; color: var(--color-surface-text); font-size: 14px; }
	.label { display: block; margin-bottom: 8px; font-size: 12px; color: var(--color-surface-text-muted); }
	.switches { display: grid; gap: 2px; }
	input[type='range'] { display: block; width: 100%; margin-top: 8px; accent-color: var(--color-primary-500); }
	input:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 3px; }
	.preview { margin-top: 8px; padding: 8px 12px; border: 1px solid var(--color-surface-border); border-radius: 999px; background: var(--color-surface-overlay); color: var(--color-surface-text); cursor: pointer; }
	.preview:hover { border-color: var(--color-primary-500); }
	.preview:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
</style>
