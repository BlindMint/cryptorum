<script lang="ts">
	let { bookId, series, libraryId, nearEnd, reachedEnd, oncontinue }: {
		bookId: number; series: string; libraryId?: string | number; nearEnd: boolean;
		reachedEnd: boolean; oncontinue: (bookId: number) => Promise<void>;
	} = $props();
	let nextIssue = $state<{ id: number; title: string } | null>(null);
	let open = $state(false);
	let message = $state('');
	let busy = $state(false);
	$effect(() => {
		const id = bookId;
		const name = series;
		const near = nearEnd;
		const library = libraryId;
		nextIssue = null; open = false;
		if (!near || !name) return;
		const controller = new AbortController();
		const query = new URLSearchParams({ current_id: String(id), direction: 'next', series: name, sort: 'series', sort_dir: 'asc', value_filter_mode: 'OR' });
		if (library) query.set('library_id', String(library));
		for (const format of ['cbz', 'cbr', 'cb7', 'cbt']) query.append('format', format);
		void (async () => {
			try {
				const response = await fetch(`/api/books/navigation?${query}`, { signal: controller.signal });
				if (!response.ok) return;
				const target = await response.json();
				if (!target.book_id || target.book_id === id) return;
				const details = await fetch(`/api/books/${target.book_id}`, { signal: controller.signal });
				if (!details.ok) return;
				const book = await details.json();
				if (!controller.signal.aborted) nextIssue = { id: target.book_id, title: book.title || 'Next issue' };
			} catch { /* Adjacent issue metadata must never interrupt reading. */ }
		})();
		return () => controller.abort();
	});
</script>
{#if reachedEnd && nextIssue}
	<div class="continuation">
		{#if open}
			<section aria-label="Continue reading" class="next-issue">
				<strong>Next in {series}</strong><span>{nextIssue.title}</span>
				<button type="button" class="accent-action" disabled={busy} onclick={async () => {
					busy = true; message = '';
					try { await oncontinue(nextIssue!.id); } catch { message = 'Could not open the next issue. Try again.'; } finally { busy = false; }
				}}>Continue reading</button>
				<button type="button" onclick={() => open = false}>Keep reading this issue</button>
				{#if message}<p role="status">{message}</p>{/if}
			</section>
		{:else}
			<button type="button" class="next-button" onclick={() => open = true}>Next issue ›</button>
		{/if}
	</div>
{/if}
<style>
	.continuation { position: absolute; right: 12px; bottom: 12px; z-index: 20; font-size: 14px; }
	.next-issue { display: grid; gap: 12px; padding: 20px; border: 1px solid var(--color-surface-border); border-radius: 12px; background: var(--color-surface-base); color: var(--color-surface-text); width: min(340px, 90vw); box-shadow: 0 4px 20px #0005; }
	button { padding: 8px 12px; border-radius: 8px; cursor: pointer; }
	.next-button { color: white; background: #111d; border: 1px solid #8888; }
</style>
