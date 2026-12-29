<script lang="ts">
	import { onDestroy, tick } from 'svelte';
	import ComicPageImage from './ComicPageImage.svelte';
	import { comicGlide } from '$lib/utils/comic-motion';
	import { comicGroupIndex, comicSnapIndex } from '$lib/utils/comic-pages';
	import type { CbxReaderSetting } from '$lib/stores/readerSettings';

	let { currentPage, fitMode, rtl, zoom, width, height, aspectRatios,
		getPageUrl, onpagechange, oncontentchange, onimageload, onimagestate, onidle, groups, imageFilter, animate = true, transition = 'auto' }: {
		groups: number[][]; imageFilter: string; animate?: boolean; onidle?: () => void;
		currentPage: number; fitMode: CbxReaderSetting['fitMode'];
		rtl: boolean; zoom: number; width: number; height: number; aspectRatios: Record<number, number>;
		transition?: ScrollBehavior;
		getPageUrl: (page: number) => string; onpagechange: (page: number) => void;
		oncontentchange: (node: HTMLDivElement | undefined) => void;
		onimageload: (page: number, event: Event) => void; onimagestate: (page: number, state: 'loading' | 'ready' | 'error') => void;
	} = $props();

	let carousel = $state<HTMLDivElement>();
	let contents = $state<(HTMLDivElement | undefined)[]>([]);
	let dragging = $state(false);
	let dragStart: { id: number; x: number; y: number; scroll: number; index: number; pan?: HTMLElement; lastX: number; lastTime: number; velocity: number } | null = null;
	let settleTimer: ReturnType<typeof setTimeout> | null = null;
	let animationFrame: number | null = null;
	function stopAnimation() {
		if (animationFrame !== null) cancelAnimationFrame(animationFrame);
		animationFrame = null;
	}
	let layoutKey = '';
	let alignmentGeneration = 0;
	let requestedIndex: number | null = null;
	let visibleIndex = $state(0);
	let retainedIndex = $state<number | null>(null);
	const activeIndex = $derived(comicGroupIndex(groups, currentPage));
	const fitPage = $derived(fitMode === 'fit-page' || fitMode === 'automatic');

	function motion(behavior: ScrollBehavior): ScrollBehavior {
		return !animate || window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : behavior;
	}
	function frameWidth() { return carousel?.getBoundingClientRect().width ?? 0; }
	function frameLeft(index: number) {
		if (!carousel) return 0;
		const slide = carousel.children[index] as HTMLElement | undefined;
		if (!slide) return index * frameWidth() * (rtl ? -1 : 1);
		const viewport = carousel.getBoundingClientRect();
		const rect = slide.getBoundingClientRect();
		return carousel.scrollLeft + (rtl ? rect.right - viewport.right : rect.left - viewport.left);
	}
	function align(index: number, behavior: ScrollBehavior, velocity = 0) {
		if (!carousel) return;
		stopAnimation();
		retainedIndex = comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length);
		const left = frameLeft(index);
		if (Math.abs(carousel.scrollLeft - left) < 0.5) {
			requestedIndex = null;
			carousel.scrollTo({ left, behavior: 'instant' });
			if (!dragStart) { carousel.style.removeProperty('scroll-snap-type'); retainedIndex = null; }
			return;
		}
		requestedIndex = index;
		if (motion(behavior) !== 'smooth') {
			carousel.scrollTo({ left, behavior: 'instant' });
			return;
		}
		carousel.style.scrollSnapType = 'none';
		const glide = comicGlide(carousel.scrollLeft, left, velocity);
		const started = performance.now();
		function frame(now: number) {
			if (!carousel) { animationFrame = null; return; }
			carousel.scrollTo({ left: glide.position(now - started), behavior: 'instant' });
			if (now - started < glide.duration) {
				animationFrame = requestAnimationFrame(frame);
			} else {
				animationFrame = null;
				settled();
			}
		}
		animationFrame = requestAnimationFrame(frame);
	}
	function settled() {
		if (settleTimer) clearTimeout(settleTimer);
		settleTimer = null;
		if (!carousel || animationFrame !== null || dragStart || dragging) return;
		if (requestedIndex !== null) {
			const target = frameLeft(requestedIndex);
			if (Math.abs(carousel.scrollLeft - target) > 1) return;
			requestedIndex = null;
		}
		carousel.style.removeProperty('scroll-snap-type');
		retainedIndex = null;
		const index = comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length);
		if (index !== activeIndex) onpagechange(groups[index][0]);
		onidle?.();
	}
	function scrollActivity() {
		if (carousel) visibleIndex = comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length);
		if (settleTimer) clearTimeout(settleTimer);
		settleTimer = setTimeout(settled, 160);
	}
	export function isBusy() { return !!dragStart || animationFrame !== null; }
	export function prepareZoom() {
		alignmentGeneration++;
		if (!carousel) return;
		const index = comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length);
		align(index, 'auto');
		if (index !== activeIndex) onpagechange(groups[index][0]);
		oncontentchange(contents[index]);
		dragStart = null;
		dragging = false;
		carousel.style.removeProperty('scroll-snap-type');
	}
	export function resetView() {
		alignmentGeneration++;
		dragStart = null;
		dragging = false;
		align(activeIndex, 'auto');
		contents[activeIndex]?.parentElement?.scrollTo({ left: 0, top: 0, behavior: 'instant' });
	}
	function beginGesture(event: PointerEvent) {
		if (!carousel || event.button !== 0 || (event.target as Element).closest('button, a')) return;
		// A second finger belongs to pinch zoom, never to a second page drag.
		if (!event.isPrimary) { prepareZoom(); return; }
		const pane = (event.target as Element).closest<HTMLElement>('.comic-page-pan');
		// Wide or zoomed pages pan inside their own frame first.
		const pan = pane && pane.scrollWidth > pane.clientWidth + 1 ? pane : undefined;

		if (settleTimer) clearTimeout(settleTimer);
		settleTimer = null;
		alignmentGeneration++;
		stopAnimation();
		const scroll = carousel.scrollLeft;
		const index = requestedIndex ?? comicSnapIndex(scroll, frameWidth(), groups.length);
		requestedIndex = null;
		// Stop at the visible position, not at the old destination. Own horizontal
		// touch movement so the browser cannot resume its previous snap animation.
		carousel.style.scrollSnapType = 'none';
		carousel.scrollTo({ left: scroll, behavior: 'instant' });
		dragStart = { id: event.pointerId, x: event.clientX, y: event.clientY, scroll: pan?.scrollLeft ?? scroll, index, pan,
			lastX: event.clientX, lastTime: performance.now(), velocity: 0 };
	}
	function moveGesture(event: PointerEvent) {
		if (!dragStart || !carousel || event.pointerId !== dragStart.id) return;
		if (!dragging) {
			const dx = Math.abs(event.clientX - dragStart.x);
			const dy = Math.abs(event.clientY - dragStart.y);
			if (dragStart.pan) {
				if (dx <= 6) return;
			} else if (dx <= 10 || dx < dy) {
				return;
			}
			dragging = true;
			carousel.style.scrollSnapType = 'none';
			carousel.setPointerCapture(event.pointerId);
		}
		event.preventDefault();
		const now = performance.now();
		dragStart.velocity = (event.clientX - dragStart.lastX) / Math.max(1, now - dragStart.lastTime);
		dragStart.lastX = event.clientX;
		dragStart.lastTime = now;
		const surface = dragStart.pan ?? carousel;
		surface.scrollLeft = dragStart.scroll - (event.clientX - dragStart.x);
	}
	function endGesture(event: PointerEvent) {
		if (!dragStart || event.pointerId !== dragStart.id) return;
		const start = dragStart;
		dragStart = null;
		if (!carousel) return;
		if (!dragging) {
			align(start.index, 'smooth');
			return;
		}
		if (carousel.hasPointerCapture(event.pointerId)) carousel.releasePointerCapture(event.pointerId);
		dragging = false;
		const delta = event.clientX - start.x;
		if (start.pan) {
			const max = start.pan.scrollWidth - start.pan.clientWidth;
			const min = rtl ? -max : 0;
			const limit = rtl ? 0 : max;
			// Only a fresh swipe starting at the image boundary turns the page.
			const atBoundary = delta > 0 ? start.scroll <= min + 2 : start.scroll >= limit - 2;
			if (!atBoundary || Math.abs(delta) < Math.max(60, frameWidth() * 0.15)) {
				align(start.index, 'auto'); return;
			}
			const index = Math.max(0, Math.min(groups.length - 1, start.index + (delta < 0 ? 1 : -1) * (rtl ? -1 : 1)));
			if (index !== activeIndex) onpagechange(groups[index][0]);
			align(index, 'smooth');
			return;
		}
		const initial = start.index;
		let index = comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length);
		if (Math.abs(delta) > frameWidth() * 0.15 || (performance.now() - start.lastTime < 100 && Math.abs(start.velocity) > 0.45)) {
			index = Math.max(0, Math.min(groups.length - 1, initial + (delta < 0 ? 1 : -1) * (rtl ? -1 : 1)));
		}
		align(index, 'smooth', performance.now() - start.lastTime < 100 ? -start.velocity : 0);
	}
	function cancelGesture() {
		if (!dragStart && !dragging) return;
		dragStart = null;
		dragging = false;
		if (carousel) align(comicSnapIndex(carousel.scrollLeft, frameWidth(), groups.length), 'smooth');
	}

	$effect(() => oncontentchange(contents[activeIndex]));
	$effect(() => {
		const index = activeIndex;
		const key = `${groups.map(group => group.join(",")).join(";")}:${rtl}:${width}:${height}`;
		const behavior = layoutKey !== key ? 'auto' : transition;
		layoutKey = key;
		const generation = ++alignmentGeneration;
		void tick().then(() => {
			if (generation === alignmentGeneration && !dragStart && activeIndex === index) align(index, behavior);
		});
	});
	onDestroy(() => { stopAnimation(); if (settleTimer) clearTimeout(settleTimer); });
</script>

<svelte:window onpointermove={moveGesture} onpointerup={endGesture} onpointercancel={cancelGesture} onblur={cancelGesture} />
<div bind:this={carousel} role="region" aria-label="Comic pages" class="comic-pager" class:dragging class:zoomed={zoom > 1.001}
	style:direction={rtl ? 'rtl' : 'ltr'} onpointerdown={beginGesture} onwheel={() => requestedIndex = null} onscroll={scrollActivity} onscrollend={settled}>
	{#each groups as pages, index (pages[0])}
		<!-- Normalize weights: raw aspect ratios below 1fr leave viewport space unused. -->
		{@const totalRatio = pages.reduce((sum, page) => sum + (aspectRatios[page] ?? 2 / 3), 0)}
		<div class="comic-slide" data-pages={pages.join(',')} data-active={index === activeIndex} inert={index !== activeIndex}>
			<div class="comic-page-pan" class:zoomed={index === activeIndex && zoom > 1.001}>
				<div class="page-viewer" class:fit-page={fitPage} class:spread={pages.length > 1}
					bind:this={contents[index]} style:zoom={index === activeIndex ? zoom : 1}
					style:width={width ? `${width}px` : undefined} style:height={height ? `${height}px` : undefined}
					style:grid-template-columns={fitPage ? pages.map(page => `minmax(0, ${100 * (aspectRatios[page] ?? 2 / 3) / totalRatio}fr)`).join(' ') : undefined}>
					{#each pages as page (page)}
						<ComicPageImage src={getPageUrl(page)} {page} ratio={aspectRatios[page] ?? 2 / 3}
							class="page-image fit-{fitMode}" filter={imageFilter}
							enabled={Math.abs(index - activeIndex) <= 2 || Math.abs(index - visibleIndex) <= 2 || index === retainedIndex}
							onload={(event) => onimageload(page, event)} onstate={(state) => onimagestate(page, state)} />
					{/each}
				</div>
			</div>
		</div>
	{/each}
</div>

<style>
	.comic-pager { display: flex; flex: 1; width: 100%; height: 100%; min-width: 0; min-height: 0; overflow-x: auto; overflow-y: hidden; scroll-snap-type: x mandatory; scrollbar-width: none; overscroll-behavior-x: contain; touch-action: pan-y; }
	.comic-pager::-webkit-scrollbar { display: none; }
	.comic-pager.dragging, .comic-pager.zoomed { scroll-snap-type: none; }
	.comic-pager.zoomed { overflow-x: hidden; }
	.comic-slide { flex: 0 0 100%; width: 100%; height: 100%; min-width: 0; scroll-snap-align: start; scroll-snap-stop: always; overflow: hidden; }
	.comic-page-pan { touch-action: pan-y; display: flex; align-items: safe center; justify-content: safe center; width: 100%; height: 100%; overflow: auto; overscroll-behavior-y: contain; scrollbar-width: none; }
	.comic-page-pan::-webkit-scrollbar { display: none; }
	.comic-page-pan.zoomed { touch-action: none; }
	.page-viewer { flex-shrink: 0; display: flex; align-items: safe center; justify-content: safe center; gap: 0; width: 100%; height: 100%; user-select: none; }
	.page-viewer.fit-page { display: grid; grid-template-rows: minmax(0, 1fr); }
	.page-viewer.fit-page :global(.page-image) { width: 100%; height: 100%; min-width: 0; min-height: 0; }
	:global(.page-image) { object-fit: contain; flex: 0 0 auto; }
	:global(.page-image.fit-fit-page), :global(.page-image.fit-automatic) { max-width: 100%; max-height: 100%; width: auto; height: auto; }
	:global(.page-image.fit-fit-width) { width: 100%; max-width: 100%; height: auto; max-height: none; }
	.page-viewer.spread :global(.page-image.fit-fit-width) { width: 50%; }
	:global(.page-image.fit-fit-height) { height: 100%; max-height: 100%; width: auto; max-width: none; }
	:global(.page-image.fit-actual-size) { width: var(--natural-width); height: var(--natural-height); max-width: none; max-height: none; }
</style>
