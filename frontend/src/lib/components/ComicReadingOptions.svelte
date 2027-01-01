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
		<div>
			<div class="reader-section-header">
				<span class="reader-section-title">Tap layout</span>
				{#if onpreview}<button type="button" class="reader-section-action" onclick={onpreview}>Show zones</button>{/if}
			</div>
			<ChoiceChips label="Tap layout" columns={2} value={settings.tapLayout} options={[{id:'default',name:'Left / right'},{id:'edge',name:'Edges'},{id:'one-handed',name:'One-handed'},{id:'disabled',name:'Menu only'}]} onchange={(value) => onchange('tapLayout', value)} />
		</div>
		<div class="reader-switch-group">{#each controls as { key, label }}<ReaderSwitch {label} checked={!!settings[key]} onchange={(value) => onchange(key, value)} />{/each}</div>
	{/if}
	{#if section === 'all' || section === 'display'}
		<div class="reader-switch-group">
			<ReaderSwitch label="Grayscale images" checked={settings.grayscale} onchange={(value) => onchange('grayscale', value)} />
			<ReaderSwitch label="Invert image colors" checked={settings.invertColors} onchange={(value) => onchange('invertColors', value)} />
		</div>
	{/if}
	{#if section === 'all' || section === 'reading'}
		{#if settings.scrollMode === 'paginated'}
			<div class="reader-switch-group">
				<ReaderSwitch label="Wide pages stand alone in spreads" checked={settings.widePagesAlone} onchange={(value) => onchange('widePagesAlone', value)} />
				<ReaderSwitch label="Use spreads automatically in landscape" checked={settings.landscapeSpreads} onchange={(value) => onchange('landscapeSpreads', value)} />
			</div>
		{:else}
			<div>
				<div class="reader-section-header">
					<label class="reader-section-title" for="comic-strip-gap">Page gap</label>
					<span class="reader-section-value">{settings.stripGap === 0 ? 'Gapless' : `${settings.stripGap}px`}</span>
				</div>
				<input id="comic-strip-gap" class="reader-range-input" type="range" min="0" max="40" step="2" value={settings.stripGap} oninput={(e) => onchange('stripGap', e.currentTarget.valueAsNumber)} />
			</div>
		{/if}
	{/if}
	{#if (section === 'all' || section === 'controls') && settings.scrollMode !== 'paginated'}
		<div>
			<div class="reader-section-header">
				<label class="reader-section-title" for="comic-strip-step">Tap / key scroll step</label>
				<span class="reader-section-value">{settings.stripStep}%</span>
			</div>
			<input id="comic-strip-step" class="reader-range-input" type="range" min="25" max="90" step="5" value={settings.stripStep} oninput={(e) => onchange('stripStep', e.currentTarget.valueAsNumber)} />
		</div>
	{/if}
</div>
<style>
	.comic-options { display: grid; gap: 14px; color: var(--color-surface-text); font-size: 13px; }
</style>
