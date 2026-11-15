<script lang="ts">
	import { onMount } from 'svelte';
	import { readerSettings } from '$lib/stores/readerSettings';

	let label = $state('');
	let datetime = $state('');
	onMount(() => {
		let timer: ReturnType<typeof setTimeout> | undefined;
		const format = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' });
		function refresh() {
			clearTimeout(timer);
			const now = new Date();
			label = format.format(now);
			datetime = now.toISOString();
			if (!document.hidden) timer = setTimeout(refresh, 60000 - Date.now() % 60000);
		}
		const unsubscribe = readerSettings.subscribe((settings) => {
			clearTimeout(timer);
			if (settings.showReaderClock) refresh();
		});
		function resume() {
			if ($readerSettings.showReaderClock) refresh();
		}
		document.addEventListener('visibilitychange', resume);
		window.addEventListener('pageshow', resume);
		window.addEventListener('focus', resume);
		return () => {
			clearTimeout(timer);
			unsubscribe();
			document.removeEventListener('visibilitychange', resume);
			window.removeEventListener('pageshow', resume);
			window.removeEventListener('focus', resume);
		};
	});
</script>

{#if $readerSettings.showReaderClock && label}
	<time {datetime} aria-label={`Current time: ${label}`}>{label}</time>
{/if}

<style>
	time { flex-shrink: 0; white-space: nowrap; font-size: 0.8125rem; font-variant-numeric: tabular-nums; color: var(--speed-reader-chrome, var(--color-surface-text)); margin-inline: 0.25rem; }
</style>
