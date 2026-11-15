<script lang="ts">
	import { onMount } from 'svelte';
	import BookCoverFrame from './BookCoverFrame.svelte';
	import { getBookReaderHref } from '$lib/utils/book-formats';
	import { getFormatColor } from '$lib/stores';

	interface ReadNextBook {
		id: number; title: string; cover_path: string; format: string;
		series: string; series_number: number; series_number_display: string;
		after_title: string;
	}
	let { cardWidth = 148, gap = 16, enabled = true, formatOnCover = true, dismissedCount = $bindable(0), onwheel }: {
		cardWidth?: number; gap?: number; enabled?: boolean; formatOnCover?: boolean; dismissedCount?: number; onwheel?: (event: WheelEvent) => void;
	} = $props();
	let books = $state<ReadNextBook[]>([]);
	let busy = $state<number | null>(null);
	let restoring = $state(false);
	let message = $state('');
	let generation = 0;
	let alive = false;
	let controller: AbortController | undefined;

	async function refresh() {
		const token = ++generation;
		controller?.abort();
		controller = new AbortController();
		try {
			const response = await fetch('/api/dashboard/read-next?limit=12', { cache: 'no-store', signal: controller.signal });
			if (!response.ok) throw new Error('Could not load Read Next.');
			const data = await response.json();
			if (!alive || generation !== token) return;
			books = data.books || [];
			dismissedCount = data.dismissed_count || 0;
		} catch (error) {
			if (error instanceof DOMException && error.name === 'AbortError') return;
			console.error('Failed to fetch Read Next:', error);
		}
	}

	async function dismiss(bookId: number) {
		busy = bookId; message = '';
		try {
			const response = await fetch('/api/dashboard/read-next/dismiss', {
				method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ book_id: bookId })
			});
			if (!response.ok) throw new Error();
			// Invalidate any refresh that began before the dismissal.
			generation++; controller?.abort();
			books = books.filter(book => book.id !== bookId);
			dismissedCount++;
			await refresh();
		} catch { message = 'Could not dismiss this suggestion. Try again.'; }
		finally { busy = null; }
	}

	export async function restore() {
		if (restoring) return;
		restoring = true;
		try {
			const response = await fetch('/api/dashboard/read-next/dismissals', { method: 'DELETE' });
			if (!response.ok) throw new Error('Could not restore suggestions. Try again.');
			await refresh();
		} finally { restoring = false; }
	}

	onMount(() => {
		alive = true;
		void refresh();
		const resume = () => { if (!document.hidden && busy === null) void refresh(); };
		window.addEventListener('focus', resume);
		window.addEventListener('pageshow', resume);
		document.addEventListener('visibilitychange', resume);
		return () => {
			alive = false; generation++; controller?.abort();
			window.removeEventListener('focus', resume);
			window.removeEventListener('pageshow', resume);
			document.removeEventListener('visibilitychange', resume);
		};
	});
</script>

{#if enabled && books.length > 0}
	<section aria-labelledby="read-next-title" class="read-next rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-3.5">
		<h2 id="read-next-title" class="mb-3 text-[1.0625rem] font-semibold text-[var(--color-surface-text)]">Read Next</h2>
		{#if message}<p role="alert" class="mb-3 text-sm text-[var(--color-surface-text)]">{message}</p>{/if}
		<div class="books" {onwheel} style:--card-width={`${cardWidth}px`} style:gap={`${gap}px`}>
			{#each books as book (book.id)}
				<article class="book">
					<div class="relative mb-1.5 overflow-hidden rounded-lg">
						<a href="/book/{book.id}" class="block" aria-label="View details for {book.title || 'book'}">
							<BookCoverFrame src={book.cover_path ? `/api/covers/${book.id}/thumb` : null} alt={book.title}
								format={book.format} mode="cover" frameClass="aspect-[2/3]" placeholderSize="md" retryCount={2} />
						</a>
						{#if formatOnCover && book.format}
							{@const color = getFormatColor(book.format)}
							<span class="cover-format-badge cover-badge-outline pointer-events-none absolute right-2 top-2 rounded px-1.5 py-0.5 text-[10px] font-medium uppercase" style:background-color={color.bg} style:color={color.text}>{book.format}</span>
						{/if}
					</div>
					<a href="/book/{book.id}" class="block truncate text-xs font-medium text-[var(--color-surface-text)]" title={book.title}>{book.title || 'Untitled'}</a>
					<a href="/library?series={encodeURIComponent(book.series)}&sort=series&sort_dir=asc" class="mt-1 block truncate text-[11px] text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)]" title="View {book.series}">{book.series} · {book.series_number_display || book.series_number}</a>
					<p class="mt-1 truncate text-[10px] text-[var(--color-surface-text-muted)]" title="After {book.after_title}">After {book.after_title || 'your completed book'}</p>
					<a href={getBookReaderHref(book.id, book.format, '/')} class="accent-action mt-2 block rounded-md px-2 py-1.5 text-center text-xs focus-visible:outline-2">Read now</a>
					<button type="button" disabled={busy !== null} onclick={() => dismiss(book.id)} aria-label="Dismiss {book.title} from Read Next" class="mt-1 w-full rounded-md px-2 py-1.5 text-xs text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-overlay)] hover:text-[var(--color-surface-text)] focus-visible:outline-2 focus-visible:outline-[var(--color-primary-500)] disabled:opacity-50">{busy === book.id ? 'Dismissing…' : 'Dismiss'}</button>
				</article>
			{/each}
		</div>
	</section>
{/if}

<style>
	.read-next { flex: none; min-width: 0; }
	.books { display: flex; align-items: flex-start; min-width: 0; overflow-x: auto; padding-bottom: 0.35rem; scrollbar-width: thin; scrollbar-color: var(--color-surface-border) transparent; }
	.book { flex: 0 0 var(--card-width); width: var(--card-width); min-width: 0; }
</style>
