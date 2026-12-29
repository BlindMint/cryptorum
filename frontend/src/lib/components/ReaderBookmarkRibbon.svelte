<script lang="ts">
	interface Props {
		bookmarked?: boolean;
		hidden?: boolean;
		topBarVisible?: boolean;
		disabled?: boolean;
		title?: string;
		onclick: () => void;
	}

	let {
		bookmarked = false,
		hidden = false,
		topBarVisible = true,
		disabled = false,
		title,
		onclick
	}: Props = $props();

	let resolvedTitle = $derived(
		title ?? (bookmarked ? 'Remove bookmark for this page' : 'Bookmark this page')
	);
</script>

<button
	type="button"
	class="reader-bookmark-ribbon"
	class:bookmarked
	class:ribbon-hidden={hidden}
	class:bar-visible={topBarVisible}
	{disabled}
	aria-pressed={bookmarked}
	aria-label={resolvedTitle}
	title={resolvedTitle}
	onclick={(event) => {
		event.stopPropagation();
		onclick();
	}}
>
	<svg class="ribbon-shape" viewBox="0 0 32 18" preserveAspectRatio="none" aria-hidden="true">
		<path d="M0 0 H32 L25 9 L32 18 H0 Z" />
	</svg>
</button>

<style>
	.reader-bookmark-ribbon {
		position: absolute;
		left: 0;
		top: 14px;
		z-index: 95;
		display: inline-flex;
		align-items: center;
		width: 24px;
		height: 22px;
		padding: 2px 0;
		border: none;
		background: transparent;
		color: var(--color-surface-text-muted, #94a3b8);
		opacity: 0.34;
		cursor: pointer;
		transition:
			top 0.22s ease,
			width 0.18s ease,
			opacity 0.18s ease,
			color 0.18s ease,
			transform 0.2s ease;
	}

	.reader-bookmark-ribbon.bar-visible {
		top: calc(var(--reader-top-bar-height, 52px) + 12px);
	}

	.reader-bookmark-ribbon:hover:not(:disabled),
	.reader-bookmark-ribbon:focus-visible {
		width: 32px;
		opacity: 0.92;
		color: var(--color-primary-400, #f97316);
		outline: none;
	}

	.reader-bookmark-ribbon:focus-visible {
		filter: drop-shadow(0 0 0 2px var(--color-primary-500, #f97316));
	}

	.reader-bookmark-ribbon.bookmarked {
		width: 30px;
		opacity: 0.94;
		color: #ef4444;
	}

	.reader-bookmark-ribbon.bookmarked:hover:not(:disabled),
	.reader-bookmark-ribbon.bookmarked:focus-visible {
		width: 34px;
		opacity: 1;
		color: #dc2626;
	}

	.reader-bookmark-ribbon.ribbon-hidden {
		transform: translateX(-100%);
		opacity: 0;
		pointer-events: none;
	}

	.reader-bookmark-ribbon:disabled {
		cursor: wait;
	}

	.ribbon-shape {
		width: 100%;
		height: 18px;
		fill: currentColor;
		filter: drop-shadow(0 2px 4px rgba(0, 0, 0, 0.35));
	}

	@media (prefers-reduced-motion: reduce) {
		.reader-bookmark-ribbon {
			transition: none;
		}
	}
</style>
