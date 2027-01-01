<script lang="ts">
	import ReaderTabs from '$lib/components/ReaderTabs.svelte';
	import ReaderClock from '$lib/components/ReaderClock.svelte';
	import ReaderPageStepper from '$lib/components/ReaderPageStepper.svelte';
	import ReaderBookmarkRibbon from '$lib/components/ReaderBookmarkRibbon.svelte';
	import { isComicDoubleTap, isComicShortTap } from '$lib/utils/comic-taps';
	import { requireReadableFile, fileResponseError } from '$lib/utils/file-availability';
	import { clampComicZoom, comicZoomScrollDelta } from '$lib/utils/comic-zoom';
	import { isComicScrollEnd, comicProgressPageAtX } from '$lib/utils/comic-progress';
	import { resolveComicSettings, splitComicPatch } from '$lib/utils/comic-settings';
	import { onMount, onDestroy, tick } from 'svelte';
	import { page } from '$app/stores';
	import { goto } from '$app/navigation';
	import { browser } from '$app/environment';
	import { readerSettings, defaultComicInteraction, cbxFitModes, cbxScrollModes, type CbxReaderSetting } from '$lib/stores/readerSettings';
	import ComicSeriesContinuation from '$lib/components/ComicSeriesContinuation.svelte';
	import ComicPageImage from '$lib/components/ComicPageImage.svelte';
	import ReaderSwitch from '$lib/components/ReaderSwitch.svelte';
	import ComicReadingOptions from '$lib/components/ComicReadingOptions.svelte';
	import { comicTapZones, comicTapAction, comicPanTarget } from '$lib/utils/comic-navigation';
	import ComicPager from '$lib/components/ComicPager.svelte';
	import { comicPageGroups, comicGroupIndex } from '$lib/utils/comic-pages';
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
	import ReaderProgressTrack from '$lib/components/ReaderProgressTrack.svelte';
	import { normalizeBookFormat } from '$lib/utils/book-formats';
	import { formatProgressLabel } from '$lib/utils/cover-progress';
	import { getReaderDisplayTitle } from '$lib/utils/reader-title';
	import { toggleReaderFullscreen } from '$lib/utils/fullscreen';
	import {
		ReadingProgressController,
		readingPositionAsLegacy,
		selectReaderFile,
		withReaderFile,
		type ReaderFile
	} from '$lib/services/reading-progress';

	const comicBookId = $derived($page.params.bookID ?? '');
	let readerError = $state('');
	let book = $state<any>(null);
	let readerFiles = $state<any[]>([]);
	let loading = $state(true);
	let numPages = $state(0);
	let currentPage = $state(1);
	let pageAspectRatios = $state<Record<number, number>>({});
	let currentSpreadPages = $state<[number, number] | null>(null);
	let savedProgress = $state<any>(null);

	let settings = $state<CbxReaderSetting>({
		...defaultComicInteraction,
		pageSpread: 'off',
		pageLayout: 'single',
		openingFitMode: 'fit-page',
		fitMode: 'fit-page',
		scrollMode: 'paginated',
		backgroundColor: '#111111',
		readingDirection: 'ltr',
		stripMaxWidthPercent: 100,
		mangaMode: false,
		panelViewEnabled: false,
		spreadHandling: 'auto',
		pageTransitionSound: false,
		showNavigationArrowsDesktop: true,
		showNavigationArrowsMobile: false,
		autoHideControls: true,
		useStandardFullscreen: false,
		vibrance: 100,
		saturation: 100
	});

	let sessionFitMode = $state<CbxReaderSetting['fitMode']>('fit-page');
	let zoom = $state(1);
	let viewerEl = $state<HTMLDivElement>();
	let comicPager = $state<{ prepareZoom: () => void; resetView: () => void; isBusy: () => boolean }>();
	let pagerTransition = $state<ScrollBehavior>('auto');
	let comicViewportSize = $state({ width: 0, height: 0 });
	let spreadRatios = $state<Record<number, number>>({});
	const effectiveSpread = $derived(settings.landscapeSpreads ? (comicViewportSize.width > comicViewportSize.height ? (settings.pageSpread === 'off' ? 'even' : settings.pageSpread) : 'off') : settings.pageSpread);
	const widePages = $derived(new Set(settings.widePagesAlone ? Object.keys(spreadRatios).map(Number).filter(page => spreadRatios[page] > 1.2) : []));
	const pagerGroups = $derived(comicPageGroups(numPages, effectiveSpread, widePages));
	const imageFilter = $derived(`saturate(${settings.saturation}%) brightness(${settings.vibrance / 100}) grayscale(${settings.grayscale ? 1 : 0}) invert(${settings.invertColors ? 1 : 0})`);
	let imageStates = $state<Record<number, 'loading' | 'ready' | 'error'>>({});
	let tapGuide = $state(false);
	const tapZones = $derived(comicTapZones(settings.tapLayout, settings.readingDirection === 'rtl'));
	let singleTapTimer: ReturnType<typeof setTimeout> | null = null;
	let lastTap: { time: number; x: number; y: number; pointerType: string } | null = null;
	let lastStripScrollAt = 0;
	let tapStopsScroll = false;
	let panTarget: { node: HTMLElement; left: number } | null = null;
	function clearTap() {
		if (singleTapTimer) clearTimeout(singleTapTimer);
		singleTapTimer = null; lastTap = null;
	}
	function commitSpreadRatios() {
		if (comicPager?.isBusy()) return;
		const wide = Object.fromEntries(Object.entries(pageAspectRatios).filter(([, ratio]) => ratio > 1.2));
		if (JSON.stringify(wide) !== JSON.stringify(spreadRatios)) spreadRatios = wide;
	}
	function imageState(page: number, state: 'loading' | 'ready' | 'error') {
		imageStates[page] = state;
		if (state !== 'ready') return;
		const isActivePage = isStripMode()
			? page === currentPage || page === numPages
			: (pagerGroups[pagerIndex] ?? [currentPage]).includes(page);
		if (isActivePage) {
			void tick().then(() => saveProgress());
		}
	}
	function panBeforeTurn(direction: -1 | 1): boolean {
		if (!settings.navigateToPan || !viewerEl || isStripMode()) return false;
		const node = viewerEl.parentElement;
		if (!node) return false;
		const rtl = getComputedStyle(node).direction === 'rtl';
		const origin = panTarget?.node === node && Math.abs(node.scrollLeft - panTarget.left) > 2 ? panTarget.left : node.scrollLeft;
		const target = comicPanTarget(Math.abs(origin), node.scrollWidth, node.clientWidth, (direction * (rtl ? -1 : 1)) as -1 | 1);
		if (target === null) { panTarget = null; return false; }
		const left = target * (rtl ? -1 : 1);
		panTarget = { node, left };
		node.scrollTo({ left, behavior: settings.animatePageTurns && !matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant' });
		return true;
	}
	function tapAction(x: number, y: number) {
		const rect = comicViewportEl?.getBoundingClientRect();
		if (!rect) return;
		const action = comicTapAction(settings.tapLayout, settings.readingDirection === 'rtl', (x - rect.left) / rect.width, (y - rect.top) / rect.height);
		if (action === 'menu') toggleTopBarFromCenterTap();
		else stepPage((action === 'forward' ? 1 : -1) * (settings.readingDirection === 'rtl' ? -1 : 1) as -1 | 1);
	}
	function queueTap(x: number, y: number, now: number, pointerType: string) {
		if (settings.doubleTapZoom && isComicDoubleTap(lastTap, { time: now, x, y, pointerType })) {
			clearTap(); changeZoom(zoom === 1 ? 2 : 1, { x, y }); return;
		}
		const pending = lastTap;
		clearTap();
		if (pending) tapAction(pending.x, pending.y);
		if (!settings.doubleTapZoom) { tapAction(x, y); return; }
		lastTap = { time: now, x, y, pointerType };
		singleTapTimer = setTimeout(() => { clearTap(); tapAction(x, y); }, 280);
	}
	const pagerIndex = $derived(comicGroupIndex(pagerGroups, currentPage));
	const canNavigateLeft = $derived(settings.readingDirection === 'rtl' ? pagerIndex < pagerGroups.length - 1 : pagerIndex > 0);
	const canNavigateRight = $derived(settings.readingDirection === 'rtl' ? pagerIndex > 0 : pagerIndex < pagerGroups.length - 1);
	const pointers = new Map<number, { x: number; y: number }>();
	let pinchDistance = 0;
	let gestureWasPinch = false;
	let comicViewportEl = $state<HTMLDivElement>();
	let stripContentEl = $state<HTMLDivElement>();
	$effect(() => {
		const viewport = isStripMode() ? stripScrollEl : comicViewportEl;
		if (!viewport) return;
		const measure = () => comicViewportSize = { width: viewport.clientWidth, height: viewport.clientHeight };
		const observer = new ResizeObserver(measure);
		observer.observe(viewport);
		measure();
		return () => observer.disconnect();
	});
	let touchPinchActive = false;
	let zoomUpdateToken = 0;
	function changeZoom(value: number, anchor?: { x: number; y: number }) {
		const nextZoom = clampComicZoom(value);
		if (nextZoom === zoom) return;
		cancelStripSeek();
		const content = isStripMode() ? stripContentEl : viewerEl;
		const viewport = isStripMode() ? stripScrollEl : viewerEl?.parentElement;
		const anchorImage = isStripMode() && anchor ? document.elementFromPoint(anchor.x, anchor.y)?.closest<HTMLElement>('.strip-page') : null;
		const anchorElement = anchorImage ?? content;
		const before = anchorElement?.getBoundingClientRect();
		const oldZoom = zoom;
		zoom = nextZoom;
		const token = ++zoomUpdateToken;
		if (!anchor || !content || !viewport || !before) return;
		void tick().then(() => {
			if (token !== zoomUpdateToken || !content.isConnected) return;
			const delta = comicZoomScrollDelta(before, anchorElement!.getBoundingClientRect(), oldZoom, nextZoom, anchor);
			viewport.scrollLeft += delta.left;
			viewport.scrollTop += delta.top;
		});
	}

	function comicTouchZoom(node: HTMLElement) {
		let distance = 0;
		function touchesInside(event: TouchEvent) {
			return Array.from(event.touches).filter(touch => touch.target instanceof Element &&
				node.contains(touch.target) && touch.target.closest('.page-viewer, .comic-page-pan, .comic-pager, .long-strip'));
		}
		function start(event: TouchEvent) {
			const touches = touchesInside(event);
			if (touches.length !== 2) return;
			const [a, b] = touches;
			distance = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
			touchPinchActive = true;
			if (!isStripMode()) comicPager?.prepareZoom();
			gestureWasPinch = true;
			readerPointerMoved = true;
			cancelStripSeek();
			if (event.cancelable) event.preventDefault();
		}
		function move(event: TouchEvent) {
			const touches = touchesInside(event);
			if (touches.length !== 2) return;
			if (event.cancelable) event.preventDefault();
			const [a, b] = touches;
			const nextDistance = Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
			gestureWasPinch = true;
			readerPointerMoved = true;
			if (distance > 0) changeZoom(zoom * nextDistance / distance, {
				x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2
			});
			distance = nextDistance;
		}
		function end(event: TouchEvent) {
			if (touchesInside(event).length < 2) {
				distance = 0;
				touchPinchActive = false;
			}
		}
		node.addEventListener('touchstart', start, { passive: false });
		node.addEventListener('touchmove', move, { passive: false });
		node.addEventListener('touchend', end);
		node.addEventListener('touchcancel', end);
		return { destroy() {
			node.removeEventListener('touchstart', start);
			node.removeEventListener('touchmove', move);
			node.removeEventListener('touchend', end);
			node.removeEventListener('touchcancel', end);
			touchPinchActive = false;
		} };
	}
	async function resetView() {
		resetInterruptedGestureState();
		const pageNum = currentPage;
		const loadToken = activeComicLoadToken;
		const token = ++zoomUpdateToken;
		if (isStripMode()) holdStripSeek(pageNum);
		zoom = 1;
		sessionFitMode = settings.fitMode;
		await tick();
		if (token !== zoomUpdateToken || loadToken !== activeComicLoadToken) return;
		if (isStripMode() && stripScrollEl) {
			stripScrollEl.scrollTo({ left: 0, top: 0, behavior: 'instant' });
			scrollToStripPage(pageNum, 'instant');
		} else {
			comicPager?.resetView();
		}
		showTopBar();
	}

	function setFitMode(value: CbxReaderSetting['fitMode']) {
		const anchor = stripScrollEl?.querySelector<HTMLElement>(`.strip-page[data-page="${currentPage}"]`);
		const horizontal = settings.scrollMode === 'long-strip';
		const rtl = settings.readingDirection === 'rtl';
		const rect = anchor?.getBoundingClientRect();
		const viewport = stripScrollEl?.getBoundingClientRect();
		const fraction = rect && viewport ? (horizontal ? (rtl ? rect.right - viewport.right : viewport.left - rect.left) / Math.max(1, rect.width) : (viewport.top - rect.top) / Math.max(1, rect.height)) : 0;
		sessionFitMode = value;
		zoomUpdateToken++;
		zoom = 1;
		if (anchor && stripScrollEl) {
			void tick().then(() => {
				if (!stripScrollEl) return;
				scrollToStripPage(currentPage, 'auto');
				if (horizontal) stripScrollEl.scrollLeft += fraction * anchor.offsetWidth * (rtl ? -1 : 1);
				else stripScrollEl.scrollTop += fraction * anchor.offsetHeight;
			});
		}
		if (!isStripMode()) void tick().then(() => viewerEl?.parentElement?.scrollTo({ left: 0, top: 0 }));
		saveComicSettings({ fitMode: value, ...(value === 'fit-width' ? { stripMaxWidthPercent: 100 } : {}) });
	}
	let leftSidebarOpen = $state(false);
	let rightSidebarOpen = $state(false);
	type LeftSidebarTab = 'pages' | 'bookmarks';
	let activeLeftTab = $state<LeftSidebarTab>('pages');
	const cbxNavigationTabs = [
		{ id: 'pages', label: 'Pages', iconOnly: true, iconPath: 'M3 3h7v7H3zM14 3h7v7h-7zM14 14h7v7h-7zM3 14h7v7H3z' },
		{ id: 'bookmarks', label: 'Bookmarks', iconOnly: true, iconPath: 'M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2Z' }
	] as const;
	const cbxBackgroundPresets = [
		{ color: '#000000', label: 'Black' },
		{ color: '#1a1d24', label: 'Charcoal' },
		{ color: '#e5e7eb', label: 'Light' },
		{ color: '#e8dec8', label: 'Sepia' }
	] as const;
	let bookmarks = $state<Array<{ id: number; cfi: string; label: string; created_at: number }>>([]);
	let bookmarkSaving = $state(false);
	let showReaderClock = $state(false);
	type SettingsTab = 'reading' | 'display' | 'controls';
	const settingsTabs: { id: SettingsTab; label: string }[] = [
		{ id: 'reading', label: 'Reading' }, { id: 'display', label: 'Display' }, { id: 'controls', label: 'Controls' }
	];
	let settingsTab = $state<SettingsTab>('reading');
	let isDraggingProgress = $state(false);
	let stripSeekPage = $state<number | null>(null);
	let stripSeekTimeout: ReturnType<typeof setTimeout> | null = null;
	function cancelStripSeek() {
		stripSeekPage = null;
		if (stripSeekTimeout) clearTimeout(stripSeekTimeout);
		stripSeekTimeout = null;
		if (stripRestoreScrollTimeout) clearTimeout(stripRestoreScrollTimeout);
		stripRestoreScrollTimeout = null;
	}
	function holdStripSeek(pageNum: number) {
		cancelStripSeek();
		stripSeekPage = pageNum;
		stripSeekTimeout = setTimeout(() => {
			cancelStripSeek();
			updateCurrentPageFromStrip();
		}, 2000);
	}
	let pendingProgressPage = $state<number | null>(null);
	let progressPreviewPage = $state<number | null>(null);
	let progressBarEl = $state<HTMLElement | null>(null);
	let activeProgressPointerId: number | null = null;
	const progressPreviewProgress = $derived(
		progressPreviewPage !== null && numPages > 1 ? ((progressPreviewPage - 1) / (numPages - 1)) * 100 : 0
	);
	const progressPreviewLabel = $derived(
		progressPreviewPage !== null && numPages > 0
			? `Page ${progressPreviewPage} / ${numPages} • ${formatProgressLabel(numPages > 1 ? ((progressPreviewPage - 1) / (numPages - 1)) * 100 : 0)}`
			: ''
	);
	let lastWheelNavigationAt = 0;
	let topBarHideTimeout: ReturnType<typeof setTimeout> | null = null;
	let lastLongStripScrollTop = 0;
	let preserveChromeAfterSeekUntil = 0;
	let sessionEnded = false;
	let handlePageExit: (() => void) | null = null;
	let requestedFormat = $state('');
	let activeFile = $state<ReaderFile | null>(null);
	let progressController: ReadingProgressController | null = null;

	let topBarVisible = $state(true);
	let stripScrollEl = $state<HTMLDivElement | null>(null);
	let stripProgressFrame: number | null = null;
	let stripProgressSaveTimeout: ReturnType<typeof setTimeout> | null = null;
	let stripRestoreScrollTimeout: ReturnType<typeof setTimeout> | null = null;
	let isRestoringCbxProgress = false;
	let closeTasksStarted = false;
	let readerPointerStart: { id: number; x: number; y: number; time: number } | null = null;
	let readerPointerMoved = false;
	let activeComicLoadToken = 0;
	let loadedComicKey = '';

	const seriesName = $derived(typeof book?.series === 'string' ? book.series.trim() : '');
	const hasSeriesOverride = $derived(!!seriesName && !!Object.keys($readerSettings.comicSeriesOverrides?.[seriesName] ?? {}).length);
	let updateGlobalDefaults = $state(false);
	let sessionSettings = $state<Partial<CbxReaderSetting>>({});
	$effect(() => {
		const resolved = resolveComicSettings($readerSettings.cbx, { ...$readerSettings.comicSeriesOverrides?.[seriesName], ...sessionSettings });
		settings = resolved;
		sessionFitMode = resolved.fitMode;
	});

	const TOP_BAR_HIDE_DELAY_MS = 2800;
	const TOP_BAR_SCROLL_DELTA = 12;
	const SEEK_SCROLL_SUPPRESS_MS = 1400;
	const STRIP_PADDING_PX = 16;

	const currentPagesReady = $derived((isStripMode() ? [currentPage] : (pagerGroups[pagerIndex] ?? [currentPage])).every(page => imageStates[page] === 'ready'));
	const readingPage = $derived(!isStripMode() && currentSpreadPages?.includes(numPages) ? numPages : currentPage);
	const displayedPage = $derived(pendingProgressPage ?? stripSeekPage ?? readingPage);
	const progress = $derived(numPages > 1 ? ((displayedPage - 1) / (numPages - 1)) * 100 : (numPages === 1 ? 100 : 0));
	const readerTitle = $derived(getReaderDisplayTitle(book, readerFiles, loading, requestedFormat));
	const currentBookmarkKey = $derived(`cbx:page:${displayedPage}`);
	const activeBookmark = $derived(bookmarks.find((entry) => entry.cfi === currentBookmarkKey) ?? null);
	const isCurrentPageBookmarked = $derived(activeBookmark !== null);
	const sortedBookmarks = $derived(
		[...bookmarks].sort((a, b) => (parseBookmarkPage(a.cfi) ?? 0) - (parseBookmarkPage(b.cfi) ?? 0))
	);

	function parseBookmarkPage(cfi: string): number | null {
		const match = /^cbx:page:(\d+)$/.exec(cfi);
		if (!match) return null;
		const parsed = Number.parseInt(match[1], 10);
		return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
	}

	async function loadBookmarks(bookId: number) {
		try {
			const res = await fetch(`/api/books/${bookId}/bookmarks`, {
				credentials: 'same-origin',
				cache: 'no-store'
			});
			if (!res.ok) return;
			const data = await res.json();
			bookmarks = Array.isArray(data) ? data : [];
		} catch {
			// Bookmarks are non-fatal if unavailable.
		}
	}

	async function toggleCurrentPageBookmark() {
		if (!book?.id || bookmarkSaving || displayedPage < 1) return;
		const key = currentBookmarkKey;
		bookmarkSaving = true;
		try {
			const existing = activeBookmark;
			if (existing) {
				const res = await fetch(`/api/books/${book.id}/bookmarks/${existing.id}`, {
					method: 'DELETE',
					credentials: 'same-origin'
				});
				if (res.ok) {
					bookmarks = bookmarks.filter((entry) => entry.id !== existing.id);
				}
			} else {
				const label = `Page ${displayedPage}`;
				const res = await fetch(`/api/books/${book.id}/bookmarks`, {
					method: 'POST',
					credentials: 'same-origin',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({
						file_id: activeFile?.id ?? 0,
						cfi: key,
						label
					})
				});
				if (res.ok) {
					const created = await res.json();
					bookmarks = [
						{ id: created.id, cfi: key, label, created_at: Math.floor(Date.now() / 1000) },
						...bookmarks
					];
				}
			}
		} catch (e) {
			console.warn('Failed to toggle comic bookmark:', e);
		} finally {
			bookmarkSaving = false;
		}
	}

	async function deleteBookmarkById(bookmarkId: number) {
		if (!book?.id) return;
		try {
			const res = await fetch(`/api/books/${book.id}/bookmarks/${bookmarkId}`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			if (res.ok) {
				bookmarks = bookmarks.filter((entry) => entry.id !== bookmarkId);
			}
		} catch (e) {
			console.warn('Failed to delete comic bookmark:', e);
		}
	}

	function updateShowClock(value: boolean) {
		showReaderClock = value;
		readerSettings.update((s) => ({ ...s, showReaderClock: value }));
		resetTopBarBehavior();
	}

	async function loadComic(bookId: string, formatParam: string | null, fileIdParam: string | null = null) {
		const nextFormat = normalizeBookFormat(formatParam);
		const nextKey = `${bookId}:${nextFormat}:${fileIdParam ?? ''}`;
		if (loadedComicKey === nextKey && book) return;

		const loadToken = ++activeComicLoadToken;
		zoom = 1;
		zoomUpdateToken++;
		cancelStripSeek();
		sessionFitMode = settings.fitMode;
		if (book && progressController && !sessionEnded) {
			await endSession();
		}
		progressController?.destroy();
		progressController = null;

		loadedComicKey = nextKey;
		loading = true;
		book = null;
		updateGlobalDefaults = false;
		sessionSettings = {};
		numPages = 0;
		currentPage = 1;
		currentSpreadPages = null;
		savedProgress = null;
		pendingProgressPage = null;
		bookmarks = [];
		leftSidebarOpen = false;
		rightSidebarOpen = false;
			sessionEnded = false;
			closeTasksStarted = false;
			readerError = '';
			requestedFormat = nextFormat;
			readerFiles = [];
			clearTap();
			pageAspectRatios = {};
			spreadRatios = {};
			imageStates = {};
			panTarget = null;

			try {
				const [res, filesRes] = await Promise.all([
					fetch(`/api/books/${bookId}`, { cache: 'no-store' }),
					fetch(`/api/books/${bookId}/files`, { cache: 'no-store' })
				]);
				if (loadToken !== activeComicLoadToken) return;
				if (!res.ok) throw new Error(await fileResponseError(res));
				if (res.ok) {
					book = await res.json();
					void readerSettings.migrateComicOverrides();
					if (!filesRes.ok) throw new Error(await fileResponseError(filesRes));
					if (filesRes.ok) {
						readerFiles = await filesRes.json();
					}
					activeFile = selectReaderFile(readerFiles, requestedFormat, ['cbz', 'cbr', 'cb7', 'cbt'], fileIdParam);
					requireReadableFile(activeFile);
					void loadBookmarks(Number(book.id));
				if (loadToken !== activeComicLoadToken) return;
				await startSession();
				const pagesRes = await fetch(withReaderFile(`/api/cbx/${bookId}/pages${requestedFormat ? `?format=${encodeURIComponent(requestedFormat)}` : ''}`, activeFile));
				if (loadToken !== activeComicLoadToken) return;
				if (!pagesRes.ok) throw new Error(await fileResponseError(pagesRes));
				if (pagesRes.ok) {
					const data = await pagesRes.json();
					numPages = data.pages;
					if (savedProgress && savedProgress.page > 0) {
						currentPage = Math.max(1, Math.min(numPages, savedProgress.page));
					} else if (savedProgress?.percent > 0 && numPages > 0) {
						currentPage = Math.max(1, Math.min(numPages, Math.round((savedProgress.percent / 100) * Math.max(0, numPages - 1)) + 1));
					}
					updateSpreadPages();
					await tick();
					if (isStripMode()) {
						isRestoringCbxProgress = true;
						scrollToStripPage(currentPage, 'auto');
						setTimeout(() => {
							isRestoringCbxProgress = false;
						}, 250);
					}
				}
			}
		} catch (e) {
			console.error('Failed to load book:', e);
			readerError = e instanceof Error ? e.message : 'Failed to load book. Check your connection and try again.';
		} finally {
			if (loadToken === activeComicLoadToken) {
				loading = false;
				if (!readerError && isStripMode()) {
					const restorePage = currentPage;
					holdStripSeek(restorePage);
					void tick().then(() => {
						if (loadToken === activeComicLoadToken) scrollToStripPage(restorePage, 'auto');
					});
				}
			}
		}
	}

	onMount(() => {
		const handleReaderVisibilityChange = () => {
			if (document.visibilityState === 'hidden') {
				resetInterruptedGestureState();
				void saveProgress(true);
			}
		};
		const unsubscribeSettings = readerSettings.subscribe(s => {
			const previousScrollMode = settings.scrollMode;
			const previousStripWidth = settings.stripMaxWidthPercent;
			showReaderClock = Boolean(s.showReaderClock);
			settings = resolveComicSettings(s.cbx, { ...s.comicSeriesOverrides?.[seriesName], ...sessionSettings });
			sessionFitMode = settings.fitMode;
			if (!settings.autoHideControls) {
				showTopBar();
			}
			if (previousScrollMode !== settings.scrollMode || previousStripWidth !== settings.stripMaxWidthPercent) {
				void tick().then(() => {
					if (isStripMode()) {
						scrollToStripPage(currentPage, 'auto');
					}
				});
			}
		});

		handlePageExit = () => {
			resetInterruptedGestureState();
			if (closeTasksStarted) return;
			void saveProgress(true);
			void readerSettings.flushPendingSave(true);
			void endSession(true);
		};
		window.addEventListener('pagehide', handlePageExit);
		window.addEventListener('beforeunload', handlePageExit);
		window.addEventListener('blur', resetInterruptedGestureState);
		document.addEventListener('visibilitychange', handleReaderVisibilityChange);

		resetTopBarBehavior();

		return () => {
			unsubscribeSettings();
			window.removeEventListener('blur', resetInterruptedGestureState);
			document.removeEventListener('visibilitychange', handleReaderVisibilityChange);
		};
	});

	$effect(() => {
		const routeBookId = comicBookId;
		const routeFormat = $page.url.searchParams.get('format');
		const routeFileId = $page.url.searchParams.get('file_id');
		if (!routeBookId) return;

		queueMicrotask(() => {
			void loadComic(routeBookId, routeFormat, routeFileId);
		});
	});

	async function saveProgress(_keepalive = false) {
		if (!book || !progressController || readerError || numPages <= 0 || loading || isRestoringCbxProgress) return;
		if (!currentPagesReady) return;
		const percent = numPages > 1 ? ((readingPage - 1) / (numPages - 1)) * 100 : (numPages === 1 ? 100 : 0);
		await progressController.checkpoint({
			readerMode: 'comic',
			percent,
			locator: { type: 'comic_page', page: readingPage, total_pages: numPages },
			reachedEnd: numPages > 0 && readingPage === numPages
		});
	}

	function updateSpreadPages() {
		const pages = pagerGroups[pagerIndex];
		currentSpreadPages = pages?.length === 2 ? [pages[0], pages[1]] : null;
	}
	function handlePagerPageChange(pageNum: number) {
		zoomUpdateToken++;
		zoom = 1;
		clearTap();
		currentPage = pageNum;
		updateSpreadPages();
		void saveProgress();
	}

	async function startSession() {
		if (!book?.id || !activeFile) return;
		progressController = new ReadingProgressController({
			bookId: book.id,
			file: activeFile,
			channel: 'standard',
			readerMode: 'comic'
		});
		const position = await progressController.start();
		savedProgress = readingPositionAsLegacy(position, 'comic');
	}

	async function endSession(keepalive = false) {
		if (sessionEnded || !progressController) return;
		sessionEnded = true;
		await progressController.end(keepalive);
	}

	function clearTopBarHideTimeout() {
		if (topBarHideTimeout) {
			clearTimeout(topBarHideTimeout);
			topBarHideTimeout = null;
		}
	}

	function controlsNeedToStayVisible() {
		return (
			loading ||
			leftSidebarOpen ||
			rightSidebarOpen ||
			isDraggingProgress || tapGuide ||
			!settings.autoHideControls
		);
	}

	function showTopBar(scheduleHide = false) {
		topBarVisible = true;
		clearTopBarHideTimeout();
		if (scheduleHide) {
			scheduleTopBarAutoHide();
		}
	}

	function hideTopBar() {
		if (!controlsNeedToStayVisible()) {
			topBarVisible = false;
		}
	}

	function toggleTopBarFromCenterTap() {
		if (controlsNeedToStayVisible()) return;
		if (topBarVisible) {
			hideTopBar();
		} else {
			showTopBar(settings.scrollMode !== 'long-strip' && settings.scrollMode !== 'infinite');
		}
	}

	function scheduleTopBarAutoHide() {
		clearTopBarHideTimeout();
		if (controlsNeedToStayVisible() || settings.scrollMode === 'long-strip' || settings.scrollMode === 'infinite') {
			return;
		}
		topBarHideTimeout = setTimeout(() => {
			if (!controlsNeedToStayVisible()) {
				topBarVisible = false;
			}
		}, TOP_BAR_HIDE_DELAY_MS);
	}

	function resetTopBarBehavior() {
		showTopBar();
		if (settings.scrollMode !== 'long-strip' && settings.scrollMode !== 'infinite') {
			scheduleTopBarAutoHide();
		}
	}

	function preserveChromeAfterSeek() {
		preserveChromeAfterSeekUntil = performance.now() + SEEK_SCROLL_SUPPRESS_MS;
		showTopBar(false);
	}


	function isStripMode() {
		return settings.scrollMode === 'long-strip' || settings.scrollMode === 'infinite';
	}

	function scheduleStripPageUpdate() {
		if (stripProgressFrame !== null) return;
		stripProgressFrame = requestAnimationFrame(() => {
			stripProgressFrame = null;
			updateCurrentPageFromStrip();
		});
	}

	function updateCurrentPageFromStrip() {
		if (!stripScrollEl || !isStripMode() || !numPages || isRestoringCbxProgress || isDraggingProgress || stripSeekPage !== null) return;
		const pages = Array.from(stripScrollEl.querySelectorAll<HTMLElement>('.strip-page[data-page]'));
		if (pages.length === 0) return;

		const containerRect = stripScrollEl.getBoundingClientRect();
		const horizontal = settings.scrollMode === 'long-strip';
		const rtl = settings.readingDirection === 'rtl';
		const anchorPosition = horizontal
			? (rtl ? containerRect.right - Math.min(160, stripScrollEl.clientWidth / 3) : containerRect.left + Math.min(160, stripScrollEl.clientWidth / 3))
			: containerRect.top + Math.min(160, stripScrollEl.clientHeight / 3);
		let activePage = currentPage;
		let activePageDistance = Number.POSITIVE_INFINITY;

		for (const pageEl of pages) {
			const pageNum = Number(pageEl.dataset.page);
			if (!Number.isFinite(pageNum)) continue;

			const rect = pageEl.getBoundingClientRect();
			const start = horizontal ? rect.left : rect.top;
			const end = horizontal ? rect.right : rect.bottom;
			if (start <= anchorPosition && end >= anchorPosition) {
				activePage = pageNum;
				activePageDistance = 0;
				break;
			}

			const distance = Math.min(Math.abs(start - anchorPosition), Math.abs(end - anchorPosition));
			if (distance < activePageDistance) {
				activePageDistance = distance;
				activePage = pageNum;
			}
		}

		const loaded = (page: HTMLElement) => imageStates[Number(page.dataset.page)] === 'ready';
		if (isComicScrollEnd(
			horizontal ? stripScrollEl.scrollLeft : stripScrollEl.scrollTop,
			horizontal ? stripScrollEl.scrollWidth : stripScrollEl.scrollHeight,
			horizontal ? stripScrollEl.clientWidth : stripScrollEl.clientHeight,
			!!pages.at(-1) && loaded(pages.at(-1)!),
			pages.every(loaded)
		)) activePage = numPages;

		if (activePage !== currentPage) {
			currentPage = activePage;
			updateSpreadPages();
			queueStripProgressSave();
		}
	}

	function scrollToStripPage(pageNum: number, behavior: ScrollBehavior = 'smooth') {
		if (!stripScrollEl) return;
		const pageEl = stripScrollEl.querySelector<HTMLElement>(`.strip-page[data-page="${pageNum}"]`);
		if (!pageEl) return;

		const rect = pageEl.getBoundingClientRect();
		const viewport = stripScrollEl.getBoundingClientRect();
		if (settings.scrollMode === 'long-strip') {
			const delta = settings.readingDirection === 'rtl' ? rect.right - viewport.right : rect.left - viewport.left;
			stripScrollEl.scrollTo({ left: stripScrollEl.scrollLeft + delta, behavior });
		} else {
			stripScrollEl.scrollTo({ top: Math.max(0, stripScrollEl.scrollTop + rect.top - viewport.top - STRIP_PADDING_PX), behavior });
		}
		updateCurrentPageFromStrip();
	}


	function handleStripPageLoad(pageNum: number, event: Event) {
		rememberPageAspect(pageNum, event);
		if (!isStripMode()) return;
		if (stripSeekPage === null && !isRestoringCbxProgress) {
			scheduleStripPageUpdate();
			return;
		}
		if (pageNum > (stripSeekPage ?? currentPage)) return;
		if (stripRestoreScrollTimeout) {
			clearTimeout(stripRestoreScrollTimeout);
		}
		stripRestoreScrollTimeout = setTimeout(() => {
			stripRestoreScrollTimeout = null;
			scrollToStripPage(stripSeekPage ?? currentPage, 'auto');
		}, 40);
	}

	function queueStripProgressSave() {
		if (stripProgressSaveTimeout) {
			clearTimeout(stripProgressSaveTimeout);
		}
		stripProgressSaveTimeout = setTimeout(() => {
			stripProgressSaveTimeout = null;
			void saveProgress();
		}, 650);
	}

	function handleReaderPointerDown(e: PointerEvent) {
		if (e.button !== 0) return;
		if (e.target instanceof Element && e.target.closest('.long-strip')) cancelStripSeek();
		if (e.target instanceof Element && e.target.closest('button, a, input, .continuation')) return;
		if (!(e.target instanceof Element) || !e.target.closest('.page-viewer, .comic-page-pan, .comic-pager, .long-strip')) return;
		panTarget = null;
		tapStopsScroll = isStripMode() && performance.now() - lastStripScrollAt < 160;
		pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
		if (pointers.size > 1) {
			clearTap();
			gestureWasPinch = true;
			const [a, b] = [...pointers.values()];
			pinchDistance = Math.hypot(a.x - b.x, a.y - b.y);
			return;
		}
		gestureWasPinch = false;
		readerPointerStart = { id: e.pointerId, x: e.clientX, y: e.clientY, time: e.timeStamp };
		readerPointerMoved = false;
	}

	function resetReaderPointerTracking() {
		readerPointerStart = null;
		readerPointerMoved = false;
	}

	function handleReaderPointerMove(e: PointerEvent) {
		const previous = pointers.get(e.pointerId);
		if (previous) pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
		if (e.pointerType === 'touch' && (touchPinchActive || pointers.size > 1)) return;
		if (!isStripMode() && pointers.size === 2) {
			const [a, b] = [...pointers.values()];
			const distance = Math.hypot(a.x - b.x, a.y - b.y);
			if (pinchDistance > 0) changeZoom(zoom * distance / pinchDistance);
			pinchDistance = distance;
			return;
		}
		if (!isStripMode() && previous && viewerEl && (zoom !== 1 || e.pointerType !== 'touch')) {
			let dy = e.clientY - previous.y;
			const viewport = viewerEl.parentElement;
			if (viewport) {
				const top = viewport.scrollTop;
				// Horizontal movement is owned by ComicPager.
				viewport.scrollTop -= dy;
				dy -= top - viewport.scrollTop;
			}
			viewerEl.scrollTop -= dy / zoom;
		}
		if (readerPointerStart) {
			const dx = e.clientX - readerPointerStart.x;
			const dy = e.clientY - readerPointerStart.y;
			if (Math.hypot(dx, dy) > 10) {
				readerPointerMoved = true; clearTap();
			}
		}

	}

	function handleReaderPointerUp(e: PointerEvent) {
		const pointerStart = readerPointerStart;
		const pointerMoved = readerPointerMoved;
		pointers.delete(e.pointerId);
		resetReaderPointerTracking();
		if (gestureWasPinch) return;

		if (controlsNeedToStayVisible()) return;
		const target = e.target as Element | null;
		if (target?.closest('input, textarea, select, [contenteditable="true"], .left-sidebar, .right-sidebar, .progress-bar, .reader-progress, .floating-nav, .continuation, button, a')) {
			return;
		}
		if (!pointerStart || pointerStart.id !== e.pointerId) return;
		if (!isComicShortTap(pointerStart.time, e.timeStamp, pointerMoved)) { clearTap(); return; }
		if (tapStopsScroll) return;
		queueTap(e.clientX, e.clientY, e.timeStamp, e.pointerType);
	}

	function handleReaderPointerCancel() {
		clearTap();
		pointers.clear();
		resetReaderPointerTracking();
	}

	onDestroy(() => {
		clearTap();
		cancelStripSeek();
		if (stripProgressFrame !== null) cancelAnimationFrame(stripProgressFrame);
		if (handlePageExit) {
			window.removeEventListener('pagehide', handlePageExit);
			window.removeEventListener('beforeunload', handlePageExit);
		}
		clearTopBarHideTimeout();
		if (stripProgressSaveTimeout) {
			clearTimeout(stripProgressSaveTimeout);
			stripProgressSaveTimeout = null;
		}
		if (stripRestoreScrollTimeout) {
			clearTimeout(stripRestoreScrollTimeout);
			stripRestoreScrollTimeout = null;
		}
		if (!closeTasksStarted) {
			void saveProgress(true);
			void endSession(true);
		}
		progressController?.destroy();
	});

	function updateSetting(key: string, value: any) {
		settings = { ...settings, [key]: value };
		saveComicSettings({ [key]: value });

		if (key === 'pageSpread') {
			updateSpreadPages();
		}
		if (key === 'scrollMode' || key === 'stripMaxWidthPercent' || key === 'readingDirection') {
			void tick().then(() => {
				if (isStripMode()) {
					scrollToStripPage(currentPage, 'auto');
				}
			});
		}

		resetTopBarBehavior();
	}

	function stepPage(visualDirection: -1 | 1) {
		clearTap();
		if (Math.abs(zoom - 1) < 0.001 && panBeforeTurn(visualDirection)) return;
		const forward = visualDirection * (settings.readingDirection === 'rtl' ? -1 : 1);
		if (isStripMode()) {
			if (!stripScrollEl) return;
			const horizontal = settings.scrollMode === 'long-strip';
			const distance = (horizontal ? stripScrollEl.clientWidth : stripScrollEl.clientHeight) * settings.stripStep / 100;
			stripScrollEl.scrollBy({ left: horizontal ? visualDirection * distance : 0, top: horizontal ? 0 : forward * distance, behavior: settings.animatePageTurns && !matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant' });
		} else {
			const index = Math.max(0, Math.min(pagerGroups.length - 1, pagerIndex + forward));
			if (pagerGroups[index]) goToPage(pagerGroups[index][0], 'smooth');
		}
	}
	function prevPage() { stepPage(-1); }
	function nextPage() { stepPage(1); }

	function goToPage(pageNum: number, behavior: ScrollBehavior = 'auto') {
		clearTap();
		zoomUpdateToken++;
		zoom = 1;
		if (pageNum >= 1 && pageNum <= numPages) {
			pagerTransition = settings.animatePageTurns ? behavior : 'auto';
			panTarget = null;
			currentPage = pageNum;
			updateSpreadPages();
			if (isStripMode()) {
				holdStripSeek(currentPage);
				void tick().then(() => scrollToStripPage(pageNum, 'auto'));
			}
			void saveProgress();
		}
	}

	function toggleLeftSidebar() {
		clearTap();
		if (rightSidebarOpen) {
			rightSidebarOpen = false;
		}
		leftSidebarOpen = !leftSidebarOpen;
		resetTopBarBehavior();
	}

	function toggleRightSidebar() {
		clearTap();
		if (leftSidebarOpen) {
			leftSidebarOpen = false;
		}
		rightSidebarOpen = !rightSidebarOpen;
		resetTopBarBehavior();
	}

	function getProgressPageFromClientX(clientX: number) {
		if (!progressBarEl || numPages <= 0) return null;
		const track = progressBarEl.querySelector('.reader-progress-track') ?? progressBarEl;
		const rect = track.getBoundingClientRect();
		return comicProgressPageAtX(clientX, rect.left, rect.width, numPages, settings.readingDirection === 'rtl');
	}

	function updateProgressDrag(clientX: number) {
		const newPage = getProgressPageFromClientX(clientX);
		if (newPage === null) return;
		pendingProgressPage = newPage;
		progressPreviewPage = newPage;
	}

	function updateProgressPreview(clientX: number) {
		const previewPage = getProgressPageFromClientX(clientX);
		if (previewPage === null) return;
		progressPreviewPage = previewPage;
	}

	function clearProgressPreview() {
		if (!isDraggingProgress) {
			progressPreviewPage = null;
		}
	}

	function handleProgressPointerDown(e: PointerEvent) {
		e.preventDefault();
		e.stopPropagation();
		showTopBar(false);
		isDraggingProgress = true;
		pendingProgressPage = null;
		activeProgressPointerId = e.pointerId;
		(e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
		updateProgressPreview(e.clientX);
		updateProgressDrag(e.clientX);
	}

	function handleProgressPointerEnter(e: PointerEvent) {
		if (e.pointerType === 'touch') return;
		updateProgressPreview(e.clientX);
	}

	function handleProgressPointerMove(e: PointerEvent) {
		if (e.pointerType !== 'touch') {
			updateProgressPreview(e.clientX);
		}
		if (!isDraggingProgress) return;
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;

		e.preventDefault();
		updateProgressDrag(e.clientX);
	}

	function finishProgressPointer(e?: PointerEvent) {
		if (!isDraggingProgress) return;
		const targetPage = pendingProgressPage;

		if (e && activeProgressPointerId !== null) {
			(e.currentTarget as HTMLElement).releasePointerCapture?.(activeProgressPointerId);
		}

		isDraggingProgress = false;
		activeProgressPointerId = null;
		pendingProgressPage = null;
		progressPreviewPage = null;

		if (targetPage !== null) {
			goToPage(targetPage);
		}
	}

	function cancelProgressPointer(e?: PointerEvent) {
		if (e && activeProgressPointerId !== null) {
			(e.currentTarget as HTMLElement).releasePointerCapture?.(activeProgressPointerId);
		} else if (progressBarEl && activeProgressPointerId !== null) {
			try {
				progressBarEl.releasePointerCapture?.(activeProgressPointerId);
			} catch {
				// The OS may have consumed the gesture and released capture already.
			}
		}

		isDraggingProgress = false;
		activeProgressPointerId = null;
		pendingProgressPage = null;
		progressPreviewPage = null;
	}

	function handleProgressPointerUp(e: PointerEvent) {
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;
		e.preventDefault();
		e.stopPropagation();
		updateProgressDrag(e.clientX);
		finishProgressPointer(e);
		preserveChromeAfterSeek();
	}

	function handleProgressPointerCancel(e: PointerEvent) {
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;
		cancelProgressPointer(e);
	}

	function resetInterruptedGestureState() {
		clearTap();
		panTarget = null;
		touchPinchActive = false;
		pointers.clear();
		cancelProgressPointer();
		resetReaderPointerTracking();
		preserveChromeAfterSeekUntil = 0;
	}

	function handleProgressBarKeydown(e: KeyboardEvent) {
		const rtl = settings.readingDirection === 'rtl';
		if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return;
		e.preventDefault();
		e.stopPropagation();
		if (e.key === 'Home') goToPage(1);
		else if (e.key === 'End') goToPage(numPages);
		else if (e.key === 'ArrowLeft') prevPage();
		else if (e.key === 'ArrowRight') nextPage();
		else if (e.key === 'ArrowUp') { if (rtl) nextPage(); else prevPage(); }
		else { if (rtl) prevPage(); else nextPage(); }
		preserveChromeAfterSeek();
	}

	function startCloseBackgroundTasks() {
		if (closeTasksStarted) return;
		closeTasksStarted = true;
		void saveProgress(true);
		void endSession(true);
	}

	function getSafeReturnPath(value: string | null) {
		if (!value) return null;
		if (!value.startsWith('/') || value.startsWith('//')) return null;
		if (value.startsWith('/login') || value.includes('/reader/')) return null;
		return value;
	}

	function getReaderReturnUrl() {
		const queryReturnTo = getSafeReturnPath($page.url.searchParams.get('returnTo'));
		if (queryReturnTo) return queryReturnTo;

		if (browser && document.referrer) {
			try {
				const referrer = new URL(document.referrer);
				if (referrer.origin === window.location.origin) {
					const referrerPath = getSafeReturnPath(`${referrer.pathname}${referrer.search}${referrer.hash}`);
					if (referrerPath) return referrerPath;
				}
			} catch {
				// Ignore invalid referrers and fall back to the book route.
			}
		}

		return book ? `/book/${book.id}` : '/book';
	}

	function handleCloseControl() {
		if (tapGuide) { tapGuide = false; return; }
		if (leftSidebarOpen || rightSidebarOpen) {
			leftSidebarOpen = false;
			rightSidebarOpen = false;
			resetTopBarBehavior();
			return;
		}
		closeReader();
	}

	function closeReader(e?: Event) {
		e?.preventDefault();
		const targetUrl = getReaderReturnUrl();
		startCloseBackgroundTasks();
		void goto(targetUrl, { replaceState: true });
	}

	function toggleFullscreen() {
		toggleReaderFullscreen(settings.useStandardFullscreen).catch(console.error);
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.defaultPrevented || (e.key !== 'Escape' && shouldIgnoreWheelNavigation(e.target))) return;
		if (e.key === ' ' && e.target instanceof Element && e.target.closest('button, a, summary')) return;
		if (tapGuide && e.key !== 'Escape') return;
		if (e.key === 'Escape') {
			if (tapGuide) { tapGuide = false; return; }
			if (rightSidebarOpen) {
				rightSidebarOpen = false;
				resetTopBarBehavior();
				document.querySelector<HTMLButtonElement>('.top-nav button[title="Settings"]')?.focus();
			} else if (leftSidebarOpen) {
				leftSidebarOpen = false;
			} else {
				void closeReader();
			}
		} else if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', ' '].includes(e.key)) {
			e.preventDefault();
			const rtl = settings.readingDirection === 'rtl';
			const direction = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1
				: (e.key === 'ArrowUp' ? -1 : 1) * (rtl ? -1 : 1);
			stepPage(direction as -1 | 1);
		} else if (e.key === 'b' || e.key === 'B') {
			e.preventDefault();
			void toggleCurrentPageBookmark();
		} else if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
			e.preventDefault();
			resetTopBarBehavior();
			toggleLeftSidebar();
		}
	}

	function shouldIgnoreWheelNavigation(target: EventTarget | null) {
		if (!(target instanceof Element)) return false;
		return !!target.closest('input, textarea, select, [contenteditable="true"], .left-sidebar, .right-sidebar, .continuation');
	}

	function handleWheelNavigation(e: WheelEvent) {
		if (e.target instanceof Element && e.target.closest('.long-strip')) cancelStripSeek();
		if (shouldIgnoreWheelNavigation(e.target)) return;
		if (e.ctrlKey || e.metaKey) {
			if (e.target instanceof Element && e.target.closest('.page-viewer, .comic-page-pan, .comic-pager, .long-strip')) {
				e.preventDefault();
				changeZoom(zoom * Math.exp(-e.deltaY * 0.005), { x: e.clientX, y: e.clientY });
			}
			return;
		}
		if (settings.scrollMode === 'long-strip' && stripScrollEl && e.target instanceof Element && e.target.closest('.long-strip')) {
			if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
				e.preventDefault();
				const delta = e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? stripScrollEl.clientWidth : 1);
				stripScrollEl.scrollLeft += delta * (settings.readingDirection === 'rtl' ? -1 : 1);
			}
			return;
		}
		if (!isStripMode() && Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
		if (zoom > 1.001 || sessionFitMode === 'fit-width' || sessionFitMode === 'actual-size' || sessionFitMode === 'fit-height') return;
		if (
			settings.scrollMode === 'long-strip' ||
			settings.scrollMode === 'infinite' ||
			shouldIgnoreWheelNavigation(e.target)
		) {
			return;
		}

		const dominantDelta = Math.abs(e.deltaY) >= Math.abs(e.deltaX) ? e.deltaY : e.deltaX;
		if (Math.abs(dominantDelta) < 12) return;

		const now = performance.now();
		if (now - lastWheelNavigationAt < 220) {
			e.preventDefault();
			return;
		}

		e.preventDefault();
		lastWheelNavigationAt = now;

		stepPage(((dominantDelta > 0 ? 1 : -1) * (settings.readingDirection === 'rtl' ? -1 : 1)) as -1 | 1);
	}

	function handleLongStripScroll(e: Event) {
		const container = e.currentTarget as HTMLElement | null;
		if (!container) return;
		lastStripScrollAt = performance.now();
		const scrollTop = settings.scrollMode === 'long-strip' ? Math.abs(container.scrollLeft) : container.scrollTop;
		scheduleStripPageUpdate();
		if (performance.now() < preserveChromeAfterSeekUntil) {
			showTopBar(false);
			lastLongStripScrollTop = scrollTop;
			return;
		}

		if (!settings.autoHideControls || controlsNeedToStayVisible()) {
			lastLongStripScrollTop = scrollTop;
			return;
		}

		const delta = scrollTop - lastLongStripScrollTop;
		if (delta > TOP_BAR_SCROLL_DELTA) {
			hideTopBar();
		}

		lastLongStripScrollTop = scrollTop;
	}

	function getPageUrl(pageNum: number): string {
		return withReaderFile(`/api/cbx/${book.id}/page/${pageNum}${requestedFormat ? `?format=${encodeURIComponent(requestedFormat)}` : ''}`, activeFile);
	}

	function rememberPageAspect(pageNumber: number, event: Event) {
		const image = event.currentTarget;
		if (image instanceof HTMLImageElement && image.naturalHeight > 0) {
			pageAspectRatios[pageNumber] = image.naturalWidth / image.naturalHeight;
			commitSpreadRatios();
		}
	}


	function saveComicSettings(patch: Partial<CbxReaderSetting>) {
		const { globalPatch, scopedPatch } = splitComicPatch(patch);
		if (Object.keys(globalPatch).length > 0) {
			readerSettings.updateComic(globalPatch, seriesName, true);
			const remaining = { ...sessionSettings };
			for (const key of Object.keys(globalPatch)) delete remaining[key as keyof CbxReaderSetting];
			sessionSettings = remaining;
		}
		if (Object.keys(scopedPatch).length > 0) {
			if (!updateGlobalDefaults && !seriesName) {
				sessionSettings = { ...sessionSettings, ...scopedPatch };
			} else {
				readerSettings.updateComic(scopedPatch, seriesName, updateGlobalDefaults);
				// Earlier temporary changes must not mask an explicitly saved value.
				const remaining = { ...sessionSettings };
				for (const key of Object.keys(scopedPatch)) delete remaining[key as keyof CbxReaderSetting];
				sessionSettings = remaining;
			}
		}
	}

	function setStripWidthPercent(value: number) {
		sessionFitMode = 'fit-width';
		zoomUpdateToken++;
		zoom = 1;
		settings = { ...settings, fitMode: 'fit-width', stripMaxWidthPercent: value };
		saveComicSettings({ fitMode: 'fit-width', stripMaxWidthPercent: value });
		void tick().then(() => {
			if (isStripMode()) scrollToStripPage(currentPage, 'auto');
		});
		resetTopBarBehavior();
	}

	$effect(() => {
		currentPage;
		updateSpreadPages();
	});

	onMount(() => {
		const handleResize = () => {
			if (isStripMode()) {
				scrollToStripPage(currentPage, 'auto');
			}
		};
		window.addEventListener('keydown', handleKeydown);
		window.addEventListener('wheel', handleWheelNavigation, { passive: false });
		window.addEventListener('resize', handleResize);
		return () => {
			window.removeEventListener('keydown', handleKeydown);
			window.removeEventListener('wheel', handleWheelNavigation);
			window.removeEventListener('resize', handleResize);
		};
	});
</script>

<svelte:head>
	<title>{readerTitle === 'Loading...' ? 'Reading' : readerTitle} - Cryptorum</title>
</svelte:head>

<div
	class="cbx-reader"
	style="background-color: {settings.backgroundColor};"
	role="presentation"
	onpointerdown={handleReaderPointerDown}
	onpointermove={handleReaderPointerMove}
	onpointerup={handleReaderPointerUp}
	onpointercancel={handleReaderPointerCancel}
>
	<!-- Top Navigation Bar -->
	<header class="top-nav" class:top-nav-hidden={!topBarVisible}>
		<div class="nav-left">
			<button
				type="button"
				onclick={handleCloseControl}
				class="nav-btn nav-close"
				title={rightSidebarOpen ? 'Close Settings (Esc)' : leftSidebarOpen ? 'Close Sidebar (Esc)' : 'Close reader (Esc)'}
				aria-label={rightSidebarOpen ? 'Close Settings' : leftSidebarOpen ? 'Close Sidebar' : 'Close reader'}
			>
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<line x1="18" y1="6" x2="6" y2="18"></line>
					<line x1="6" y1="6" x2="18" y2="18"></line>
				</svg>
			</button>

			<button
				type="button"
				onclick={toggleLeftSidebar}
				class="nav-btn"
				class:active={leftSidebarOpen}
				aria-expanded={leftSidebarOpen}
				title="Navigation sidebar"
				aria-label="Toggle navigation sidebar"
			>
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<rect x="3" y="3" width="18" height="18" rx="2"></rect>
					<line x1="9" y1="3" x2="9" y2="21"></line>
				</svg>
			</button>

			<ReaderPageStepper
				currentPage={displayedPage}
				totalPages={numPages}
				disabled={loading || numPages <= 0 || !!readerError}
				canPrev={isStripMode() ? (settings.readingDirection === 'rtl' ? displayedPage < numPages : displayedPage > 1) : canNavigateLeft}
				canNext={isStripMode() ? (settings.readingDirection === 'rtl' ? displayedPage > 1 : displayedPage < numPages) : canNavigateRight}
				onPrev={prevPage}
				onNext={nextPage}
				onJump={(target) => goToPage(target)}
			/>
		</div>

		<div class="nav-center">
			<span class="book-title" title={readerTitle}>{readerTitle}</span>
		</div>

		<div class="nav-right">
			<ReaderClock />
			<button type="button" class="nav-btn" onclick={resetView} disabled={loading || numPages === 0 || !!readerError} title="Reset view" aria-label="Reset view">
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<path d="M3 10a9 9 0 1 1 2.6 8.4M3 4v6h6" />
					<rect x="9" y="8" width="6" height="9" rx="1" />
				</svg>
			</button>
			<button
				type="button"
				onclick={toggleRightSidebar}
				class="nav-btn"
				class:active={rightSidebarOpen}
				aria-expanded={rightSidebarOpen}
				title="Settings"
				aria-label="Comic settings"
			>
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<circle cx="12" cy="12" r="3"></circle>
					<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z"></path>
				</svg>
			</button>

			<button type="button" onclick={toggleFullscreen} class="nav-btn" title="Fullscreen" aria-label="Toggle fullscreen">
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<polyline points="15 3 21 3 21 9"></polyline>
					<polyline points="9 21 3 21 3 15"></polyline>
					<line x1="21" y1="3" x2="14" y2="10"></line>
					<line x1="3" y1="21" x2="10" y2="14"></line>
				</svg>
			</button>
		</div>

		<ReaderProgressTrack
			direction={settings.readingDirection === 'rtl' ? 'rtl' : 'ltr'}
			bind:element={progressBarEl}
			progress={progress}
			visible={topBarVisible}
			variant="top"
			interactive={true}
			showThumb={true}
			ariaLabel="Reading progress"
			ariaValueMin={1}
			ariaValueMax={Math.max(numPages, currentPage)}
			ariaValueNow={displayedPage}
			previewLabel={progressPreviewLabel}
			previewProgress={progressPreviewProgress}
			onpointerdown={(e) => handleProgressPointerDown(e)}
			onpointerenter={(e) => handleProgressPointerEnter(e)}
			onpointerleave={() => clearProgressPreview()}
			onpointermove={(e) => handleProgressPointerMove(e)}
			onpointerup={(e) => handleProgressPointerUp(e)}
			onpointercancel={(e) => handleProgressPointerCancel(e)}
			onkeydown={handleProgressBarKeydown}
		/>
	</header>

	{#if !loading && numPages > 0 && !readerError}
		<ReaderBookmarkRibbon
			bookmarked={isCurrentPageBookmarked}
			hidden={leftSidebarOpen}
			disabled={bookmarkSaving}
			onclick={() => void toggleCurrentPageBookmark()}
		/>
	{/if}

	<!-- Main Content Area -->
	<div class="main-content">
		{#if leftSidebarOpen || rightSidebarOpen}
			<button
				type="button"
				class="sidebar-close-overlay"
				onclick={() => { leftSidebarOpen = false; rightSidebarOpen = false; }}
				aria-label="Close sidebar"
			></button>
		{/if}

		<!-- Left Sidebar - Page Thumbnails & Bookmarks -->
		<aside class="left-sidebar" class:open={leftSidebarOpen}>
			<ReaderTabs tabs={cbxNavigationTabs} value={activeLeftTab} idPrefix="cbx-navigation" label="Comic navigation tabs" onchange={(value) => activeLeftTab = value} />
			<div class="sidebar-content" id={`cbx-navigation-panel-${activeLeftTab}`} role="tabpanel" aria-labelledby={`cbx-navigation-tab-${activeLeftTab}`} tabindex="0">
				{#if activeLeftTab === 'pages'}
					<div class="sidebar-scroll">
						<div class="thumbnails-panel">
							{#each Array(numPages) as _, i}
								<button
									type="button"
									onclick={() => { goToPage(i + 1); leftSidebarOpen = false; }}
									class="thumbnail-item"
									class:active={currentPage === i + 1}
								>
									<img src={leftSidebarOpen && activeLeftTab === 'pages' ? getPageUrl(i + 1) : undefined} alt="Page {i + 1}" class="thumbnail-image" loading="lazy" decoding="async" />
									<span class="thumbnail-number">{i + 1}</span>
								</button>
							{/each}
						</div>
					</div>
				{:else}
					<div class="sidebar-panel-stack">
						<div class="reader-panel-header">
							<button
								type="button"
								class="bookmark-panel-button"
								class:active={isCurrentPageBookmarked}
								disabled={bookmarkSaving}
								onclick={() => void toggleCurrentPageBookmark()}
							>
								<svg class="icon-sm" viewBox="0 0 24 24" fill={isCurrentPageBookmarked ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2" aria-hidden="true">
									<path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"></path>
								</svg>
								<span>{isCurrentPageBookmarked ? `Remove bookmark (p. ${displayedPage})` : `Add bookmark (p. ${displayedPage})`}</span>
							</button>
						</div>
						<div class="sidebar-scroll">
							{#if sortedBookmarks.length > 0}
								<ul class="reader-list">
									{#each sortedBookmarks as bm (bm.id)}
										{@const pageNum = parseBookmarkPage(bm.cfi)}
										<li class="reader-list-row" class:active={pageNum === displayedPage}>
											<button
												type="button"
												class="bookmark-jump-btn"
												onclick={() => {
													if (pageNum) {
														goToPage(pageNum);
														leftSidebarOpen = false;
													}
												}}
											>
												<span class="bookmark-label reader-list-row-content">{bm.label || (pageNum ? `Page ${pageNum}` : bm.cfi)}</span>
												{#if pageNum}
													<span class="bookmark-page">p. {pageNum}</span>
												{/if}
											</button>
											<button
												type="button"
												class="bookmark-delete-btn reader-list-row-actions"
												aria-label="Delete bookmark"
												title="Remove bookmark"
												onclick={() => void deleteBookmarkById(bm.id)}
											>×</button>
										</li>
									{/each}
								</ul>
							{:else}
								<p class="empty-message">No bookmarks yet. Click above or tap the bookmark ribbon to save a page.</p>
							{/if}
						</div>
					</div>
				{/if}
			</div>
		</aside>

		<!-- CBX Container -->
		<div
			class="cbx-container" class:paginated={!isStripMode()} bind:this={comicViewportEl} use:comicTouchZoom
		>
			{#if loading}
				<div class="loading-state" aria-live="polite">
					<div class="loading-spinner"></div>
					<p>Loading comic...</p>
				</div>
			{:else if numPages > 0 && !readerError}
				{#if settings.scrollMode === 'long-strip' || settings.scrollMode === 'infinite'}
					<div class="long-strip" style:padding-block={settings.stripGap === 0 ? '0' : undefined} class:horizontal-strip={settings.scrollMode === 'long-strip'} style:direction={settings.scrollMode === 'long-strip' && settings.readingDirection === 'rtl' ? 'rtl' : 'ltr'} bind:this={stripScrollEl} onscroll={handleLongStripScroll}>
						<div class="strip-content" style:gap={`${settings.stripGap}px`} bind:this={stripContentEl} style:zoom={zoom} style:width={comicViewportSize.width ? `${comicViewportSize.width}px` : undefined} style:height={settings.scrollMode === 'long-strip' && comicViewportSize.height ? `${comicViewportSize.height / zoom}px` : undefined} class:strip-fit-page={sessionFitMode === 'fit-page' || sessionFitMode === 'automatic'} class:strip-fit-height={sessionFitMode === 'fit-height'}>
							{#each Array(numPages) as _, i (i)}
								{@const pageNum = i + 1}
								<ComicPageImage src={getPageUrl(pageNum)} page={pageNum} observe
									eager={Math.abs(pageNum - (stripSeekPage ?? currentPage)) <= 2}
									ratio={pageAspectRatios[pageNum] ?? 2 / 3} class="strip-page" filter={imageFilter}
									onload={(event) => handleStripPageLoad(pageNum, event)} onstate={(state) => imageState(pageNum, state)}
									style={`width: ${sessionFitMode === 'fit-width' ? settings.stripMaxWidthPercent + '%' : sessionFitMode === 'fit-page' || sessionFitMode === 'automatic' ? `min(100%, calc((100dvh - 32px) * ${pageAspectRatios[pageNum] ?? 2 / 3}))` : sessionFitMode === 'actual-size' ? 'var(--natural-width)' : 'auto'};`} />
							{/each}
						</div>
					</div>
				{:else}
					<ComicPager {imageFilter} groups={pagerGroups} animate={settings.animatePageTurns} onidle={commitSpreadRatios} bind:this={comicPager} {currentPage}
						fitMode={sessionFitMode} rtl={settings.readingDirection === 'rtl'} {zoom}
						width={comicViewportSize.width} height={comicViewportSize.height} aspectRatios={pageAspectRatios}
						{getPageUrl} transition={pagerTransition}
						onpagechange={handlePagerPageChange} oncontentchange={(node) => viewerEl = node}
						onimageload={rememberPageAspect}
						onimagestate={imageState} />

				{/if}
			{:else}
				<div class="error-message">
					<p>{readerError || 'No readable pages were found. The archive may be damaged or unsupported.'}</p>
					<button type="button" class="btn" onclick={() => window.location.reload()}>Try again</button>
				<a href={getReaderReturnUrl()} class="btn">Back to book</a>
				</div>
			{/if}
		</div>

		{#if !loading && numPages > 0 && !readerError && !isStripMode()}
			<!-- Viewport navigation stays outside the scrolling comic surface. -->
			<button
				type="button"
				class="floating-nav floating-prev"
				class:hide-desktop-arrows={!settings.showNavigationArrowsDesktop}
				class:hide-mobile-arrows={!settings.showNavigationArrowsMobile}
				onclick={() => { leftSidebarOpen = false; rightSidebarOpen = false; prevPage(); }}
				aria-label="Previous page"
				disabled={!canNavigateLeft}
			>
				<svg class="icon-lg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<polyline points="15 18 9 12 15 6"></polyline>
				</svg>
			</button>
			<button
				type="button"
				class="floating-nav floating-next"
				class:hide-desktop-arrows={!settings.showNavigationArrowsDesktop}
				class:hide-mobile-arrows={!settings.showNavigationArrowsMobile}
				onclick={() => { leftSidebarOpen = false; rightSidebarOpen = false; nextPage(); }}
				aria-label="Next page"
				disabled={!canNavigateRight}
			>
				<svg class="icon-lg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<polyline points="9 18 15 12 9 6"></polyline>
				</svg>
			</button>
		{/if}

		{#if settings.showPageNumber && !topBarVisible && !loading}
			<div class="floating-page-number" aria-live="off">{currentPage} / {numPages}</div>
		{/if}
		{#if tapGuide}
			<button type="button" class="tap-guide" class:one-handed-guide={settings.tapLayout === 'one-handed'} aria-label="Dismiss tap zone guide" onclick={(e) => { e.stopPropagation(); tapGuide = false; clearTap(); }}>
				{#each tapZones as zone}
					<span class="tap-zone {zone.action}" style:left={`${zone.left * 100}%`} style:top={`${zone.top * 100}%`} style:width={`${zone.width * 100}%`} style:height={`${zone.height * 100}%`}><span>{zone.action === 'menu' ? 'Menu' : zone.action === 'forward' ? 'Next' : 'Previous'}</span></span>
				{/each}
				<span class="guide-caption">Tap anywhere to close</span>
			</button>
		{/if}

		{#if book?.series && numPages > 0}
			<ComicSeriesContinuation bookId={book.id} series={book.series} libraryId={book.library_id}
				hidden={leftSidebarOpen || rightSidebarOpen || tapGuide} bottomInset={0} oninteract={clearTap}
				nearEnd={readingPage >= numPages - 3} reachedEnd={readingPage === numPages && currentPagesReady}
				oncontinue={async (id) => { await saveProgress(); await readerSettings.flushPendingSave(); await goto(`/reader/cbx/${id}`); }} />
		{/if}

		<!-- Right Sidebar - Settings -->
		<aside class="right-sidebar" class:open={rightSidebarOpen} aria-label="Comic settings" inert={!rightSidebarOpen}>
			<ReaderTabs tabs={settingsTabs} value={settingsTab} idPrefix="comic" label="Comic settings tabs" onchange={(value) => settingsTab = value} />
			{#key settingsTab}
				<div class="settings-content" id={`comic-panel-${settingsTab}`} role="tabpanel" aria-labelledby={`comic-tab-${settingsTab}`} tabindex="0">
					<div class="reader-settings-sections">
						{#if settingsTab === 'reading'}
							<div class="reader-settings-section scope-strip">
								<ReaderSwitch
									label="Update global defaults"
									description={`Applies to ${updateGlobalDefaults ? 'global defaults' : seriesName || 'this reading session'}`}
									checked={updateGlobalDefaults}
									onchange={(value) => updateGlobalDefaults = value}
								/>
								{#if !seriesName && !updateGlobalDefaults}
									<p class="reader-section-help">Assign a series to remember per-series settings, or enable global defaults for all comics.</p>
								{/if}
								{#if seriesName && hasSeriesOverride}
									<div class="scope-actions">
										<button type="button" class="reader-section-action" onclick={() => readerSettings.resetComicSeries(seriesName)}>Reset series to defaults</button>
									</div>
								{/if}
							</div>

							<div class="reader-settings-section">
								<div class="reader-section-header">
									<span class="reader-section-title">Page Size</span>
								</div>
								<ChoiceChips label="Page size" value={sessionFitMode} options={cbxFitModes.filter(mode => mode.id !== 'automatic')}
									onchange={(value) => setFitMode(value as CbxReaderSetting['fitMode'])} />
							</div>

							<div class="reader-settings-section">
								<div class="reader-section-header">
									<span class="reader-section-title">Scroll Mode</span>
								</div>
								<ChoiceChips label="Scroll mode" columns={2} value={settings.scrollMode} options={cbxScrollModes}
									onchange={(value) => updateSetting('scrollMode', value)} />
							</div>

							{#if isStripMode()}
								<div class="reader-settings-section">
									<div class="reader-section-header">
										<label class="reader-section-title" for="comic-strip-width">Strip Width</label>
										<div class="cbx-header-meta">
											{#if settings.stripMaxWidthPercent !== 100}
												<button type="button" class="reader-section-action" onclick={() => setStripWidthPercent(100)}>Reset</button>
											{/if}
											<span class="reader-section-value">{settings.stripMaxWidthPercent}%</span>
										</div>
									</div>
									<input id="comic-strip-width" type="range" min="50" max="150" value={settings.stripMaxWidthPercent}
										oninput={(e) => setStripWidthPercent(parseInt(e.currentTarget.value))} class="reader-range-input" style="width: 100%;" />
								</div>
							{/if}

							<div class="reader-settings-section">
								<div class="reader-section-header">
									<span class="reader-section-title">Reading Direction</span>
								</div>
								<ChoiceChips label="Reading direction" columns={2} value={settings.readingDirection}
									options={[{ id: 'ltr', name: 'Left to right' }, { id: 'rtl', name: 'Right to left' }]}
									onchange={(value) => updateSetting('readingDirection', value)} />
							</div>

							{#if !isStripMode()}
								<div class="reader-settings-section">
									<div class="reader-section-header">
										<span class="reader-section-title">Page Spread</span>
									</div>
									<ChoiceChips label="Page spread" columns={3} value={settings.pageSpread}
										options={[{ id: 'off', name: 'Off' }, { id: 'even', name: 'Even' }, { id: 'odd', name: 'Odd' }]}
										onchange={(value) => updateSetting('pageSpread', value)} />
								</div>
							{/if}

							<div class="reader-settings-section">
								<ComicReadingOptions {settings} section="reading" onchange={updateSetting} />
							</div>

						{:else if settingsTab === 'display'}
							<div class="reader-settings-section">
								<div class="reader-section-header">
									<label class="reader-section-title" for="comic-background">Background</label>
								</div>
								<div class="bg-swatch-row">
									{#each cbxBackgroundPresets as preset}
										<button
											type="button"
											class="bg-swatch-btn"
											class:active={settings.backgroundColor.toLowerCase() === preset.color}
											title={preset.label}
											aria-label={`${preset.label} background`}
											onclick={() => updateSetting('backgroundColor', preset.color)}
										>
											<span class="bg-swatch-dot" style="background-color: {preset.color};"></span>
										</button>
									{/each}
									<input id="comic-background" type="color" value={settings.backgroundColor} oninput={(e) => updateSetting('backgroundColor', e.currentTarget.value)} class="color-input" title="Custom background color" aria-label="Custom background color" />
								</div>
							</div>

							<div class="reader-settings-section">
								<div class="reader-section-header">
									<span class="reader-section-title">Image Adjustments</span>
									{#if settings.vibrance !== 100 || settings.saturation !== 100 || settings.grayscale || settings.invertColors}
										<button
											type="button"
											class="reader-section-action"
											onclick={() => {
												updateSetting('vibrance', 100);
												updateSetting('saturation', 100);
												updateSetting('grayscale', false);
												updateSetting('invertColors', false);
											}}
										>
											Reset
										</button>
									{/if}
								</div>
								<div class="cbx-slider-stack">
									<div>
										<div class="cbx-sub-header">
											<label class="cbx-sub-label" for="comic-brightness">Brightness</label>
											<span class="reader-section-value">{settings.vibrance}%</span>
										</div>
										<input id="comic-brightness" type="range" min="0" max="200" value={settings.vibrance} oninput={(e) => updateSetting('vibrance', parseInt(e.currentTarget.value))} class="reader-range-input" style="width: 100%;" />
									</div>
									<div>
										<div class="cbx-sub-header">
											<label class="cbx-sub-label" for="comic-saturation">Saturation</label>
											<span class="reader-section-value">{settings.saturation}%</span>
										</div>
										<input id="comic-saturation" type="range" min="0" max="200" value={settings.saturation} oninput={(e) => updateSetting('saturation', parseInt(e.currentTarget.value))} class="reader-range-input" style="width: 100%;" />
									</div>
									<ComicReadingOptions {settings} section="display" onchange={updateSetting} />
								</div>
								<p class="reader-section-help">Image adjustments apply to all comics.</p>
							</div>

						{:else}
							<div class="reader-settings-section">
								<ComicReadingOptions {settings} section="controls" onchange={updateSetting} onpreview={() => { rightSidebarOpen = false; tapGuide = true; clearTap(); }} />
							</div>

							<div class="reader-settings-section">
								<div class="reader-section-header">
									<span class="reader-section-title">Interface</span>
								</div>
								<div class="reader-switch-group">
									<ReaderSwitch label="Show page arrows on desktop" checked={settings.showNavigationArrowsDesktop} onchange={(value) => updateSetting('showNavigationArrowsDesktop', value)} />
									<ReaderSwitch label="Show page arrows on mobile" description="Applies to screens up to 768px wide" checked={settings.showNavigationArrowsMobile} onchange={(value) => updateSetting('showNavigationArrowsMobile', value)} />
									<ReaderSwitch label="Auto-hide controls" checked={settings.autoHideControls} onchange={(value) => updateSetting('autoHideControls', value)} />
									<ReaderSwitch label="Show clock" checked={showReaderClock} onchange={updateShowClock} />
									<ReaderSwitch label="Use standard fullscreen" checked={settings.useStandardFullscreen} onchange={(value) => updateSetting('useStandardFullscreen', value)} />
								</div>
								<p class="reader-section-help">Controls apply to all comics.</p>
							</div>

							<div class="reader-settings-section">
								<button type="button" class="reader-reset-btn" onclick={() => readerSettings.resetToDefaults('cbx')}>Reset to Defaults</button>
							</div>
						{/if}
					</div>
				</div>
			{/key}
		</aside>
	</div>
</div>

<style>
	.cbx-container, .long-strip, .page-viewer { scrollbar-width: none; }
	.cbx-container::-webkit-scrollbar, .long-strip::-webkit-scrollbar, .page-viewer::-webkit-scrollbar { display: none; }
	.tap-guide { position: absolute; inset: 0; z-index: 60; border: 0; cursor: pointer; color: white; }
	.tap-zone { position: absolute; display: flex; align-items: center; justify-content: center; background: #384454dd; border: 1px solid white; font-size: 20px; }
	.one-handed-guide .tap-zone.menu > span { position: absolute; top: 12%; }
	.tap-zone.forward { background: #1b6344dd; }
	.tap-zone.backward { background: #75422cdd; }
	.guide-caption { position: absolute; bottom: 20px; left: 20%; right: 20%; border-radius: 8px; padding: 8px; background: #111; color: white; }
	.floating-page-number { position: absolute; bottom: 12px; left: 50%; transform: translateX(-50%); pointer-events: none; color: white; padding: 4px 10px; font-size: 12px; font-weight: 600; -webkit-text-stroke: 2px #111; paint-order: stroke fill; text-shadow: -1px -1px 1px #111, 1px -1px 1px #111, -1px 1px 1px #111, 1px 1px 1px #111; }

	.cbx-reader {
		touch-action: pan-x pan-y;
		--reader-top-bar-height: 52px;
		position: fixed;
		inset: 0;
		z-index: 9999;
		display: flex;
		flex-direction: column;
		font-family: system-ui, -apple-system, sans-serif;
		overflow: hidden;
		min-width: 0;
	}

	.top-nav {
		position: absolute;
		top: 0;
		left: 0;
		right: 0;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		column-gap: 12px;
		height: var(--reader-top-bar-height);
		padding: 0 10px;
		background: var(--color-surface-base, #0f172a);
		border-bottom: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		flex-shrink: 0;
		z-index: 150;
		isolation: isolate;
		transform: translateY(0);
		transition: opacity 0.22s ease, transform 0.22s ease;
		will-change: transform, opacity;
	}

	.top-nav-hidden {
		transform: translateY(-100%);
		opacity: 0;
		pointer-events: none;
	}

	.nav-left, .nav-right {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}

	.nav-center {
		display: flex;
		align-items: center;
		justify-content: center;
		min-width: 0;
		overflow: hidden;
		padding: 0 6px;
		text-align: center;
	}

	.nav-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 38px;
		height: 38px;
		flex-shrink: 0;
		border: 1px solid transparent;
		border-radius: 8px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.nav-btn:hover:not(:disabled) {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.nav-btn:focus-visible {
		outline: 2px solid var(--color-primary-500, #f97316);
		outline-offset: 2px;
	}

	.nav-btn:disabled {
		opacity: 0.3;
		cursor: not-allowed;
	}

	.nav-btn.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 55%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 12%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.nav-btn.active:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 70%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 18%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.book-title {
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 13px;
		font-weight: 500;
		line-height: 1.25;
		max-width: 100%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.icon { width: 19px; height: 19px; }
	.icon-sm { width: 16px; height: 16px; }
	.icon-lg { width: 24px; height: 24px; }

	.main-content {
		min-height: 0;
		flex: 1;
		display: flex;
		overflow: hidden;
		position: relative;
	}

	.sidebar-close-overlay {
		position: absolute;
		inset: 0;
		z-index: 110;
		background: transparent;
		border: none;
		padding: 0;
		cursor: pointer;
	}

	.left-sidebar {
		position: absolute;
		left: 0;
		top: var(--reader-top-bar-height);
		bottom: 0;
		width: 280px;
		max-width: min(300px, 88vw);
		display: flex;
		flex-direction: column;
		background: var(--color-surface-base, #0f172a);
		border-right: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		box-shadow: 12px 0 36px rgb(0 0 0 / 0.24);
		transform: translateX(-100%);
		transition: transform 0.24s ease-in-out;
		z-index: 120;
	}

	.left-sidebar.open { transform: translateX(0); }

	.sidebar-content {
		flex: 1;
		min-height: 0;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}
	.sidebar-content:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: -3px; }

	.sidebar-panel-stack {
		flex: 1;
		min-height: 0;
		display: flex;
		flex-direction: column;
	}

	.sidebar-scroll {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	.bookmark-panel-button {
		width: 100%;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		padding: 8px 12px;
		border: 1px solid color-mix(in srgb, var(--color-primary-500) 55%, transparent);
		border-radius: 7px;
		background: color-mix(in srgb, var(--color-primary-500) 14%, var(--color-surface-overlay));
		color: var(--color-primary-300);
		font-size: 12.5px;
		font-weight: 500;
		cursor: pointer;
		transition: background-color 140ms ease, border-color 140ms ease, color 140ms ease;
	}

	.bookmark-panel-button:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 75%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 22%, var(--color-surface-overlay));
	}

	.bookmark-panel-button.active {
		border-color: rgba(239, 68, 68, 0.45);
		background: rgba(239, 68, 68, 0.14);
		color: #fca5a5;
	}

	.bookmark-panel-button.active:hover:not(:disabled) {
		border-color: rgba(239, 68, 68, 0.65);
		background: rgba(239, 68, 68, 0.22);
	}

	.bookmark-panel-button:disabled {
		opacity: 0.5;
		cursor: wait;
	}

	.bookmark-jump-btn {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		text-align: left;
		background: transparent;
		border: none;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		line-height: 1.4;
		cursor: pointer;
		padding: 9px 6px 9px 12px;
	}

	.reader-list-row.active .bookmark-label {
		color: var(--color-primary-300);
	}

	.bookmark-label {
		display: block;
		min-width: 0;
		flex: 1;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.bookmark-page {
		flex-shrink: 0;
		font-size: 12px;
		font-variant-numeric: tabular-nums;
		color: var(--color-primary-300);
	}

	.bookmark-delete-btn {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		margin-right: 6px;
		background: transparent;
		border: none;
		color: var(--color-surface-text-muted, #94a3b8);
		cursor: pointer;
		font-size: 16px;
		line-height: 1;
		border-radius: 5px;
	}

	.bookmark-delete-btn:hover {
		background: rgba(239, 68, 68, 0.16);
		color: #f87171;
	}

	.empty-message {
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12.5px;
		line-height: 1.45;
		text-align: center;
		padding: 20px 14px;
		margin: 0;
	}

	.thumbnails-panel {
		display: grid;
		grid-template-columns: repeat(2, 1fr);
		gap: 8px;
		padding: 8px;
	}

	.thumbnail-item {
		aspect-ratio: 3/4;
		content-visibility: auto;
		contain-intrinsic-size: 96px 144px;
		position: relative;
		display: block;
		overflow: hidden;
		border: 2px solid transparent;
		border-radius: 4px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12px;
		cursor: pointer;
		transition: all 0.15s;
	}

	.thumbnail-item:hover { border-color: var(--color-surface-border, rgba(55, 65, 81, 0.6)); }
	.thumbnail-item.active { border-color: var(--color-primary-500, #22c55e); }

	.thumbnail-image {
		width: 100%;
		height: 100%;
		object-fit: cover;
		display: block;
	}

	.thumbnail-number {
		position: absolute;
		left: 6px;
		bottom: 6px;
		padding: 2px 6px;
		border-radius: 999px;
		background: rgba(15, 23, 42, 0.82);
		color: #f8fafc;
		font-size: 11px;
		font-weight: 600;
		line-height: 1.2;
	}

	.cbx-container {
		flex: 1;
		display: flex;
		align-items: center;
		justify-content: safe center;
		align-items: safe center;
		overflow: auto;
		position: relative;
		min-width: 0;
	}

	.cbx-container { box-sizing: border-box; min-height: 0; }

	.cbx-container.paginated { overflow: hidden; }

	.long-strip {
		width: 100%;
		height: 100%;
		overflow-y: auto;
		overflow-x: auto;
		padding: 16px 0;
		box-sizing: border-box;
	}

	.strip-content {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 8px;
		width: 100%;
		min-width: 0;
		margin: 0 auto;
	}

	.horizontal-strip { padding: 0; }
	.horizontal-strip .strip-content {
		flex-direction: row;
		height: 100%;
		align-items: safe center;
	}

	.strip-fit-page :global(.strip-page) {
		max-width: 100%;
		max-height: calc(100dvh - 32px);
	}
	.strip-content.strip-fit-height :global(.strip-page) {
		height: calc(100dvh - 32px);
	}

	.strip-content :global(.strip-page) {
		display: block;
		height: auto;
		max-width: none;
		object-fit: contain;
		flex: 0 0 auto;
		box-shadow: 0 1px 4px rgba(0, 0, 0, 0.18);
	}

	.floating-nav {
		position: absolute;
		top: 50%;
		transform: translateY(-50%);
		width: 48px;
		height: 80px;
		display: flex;
		align-items: center;
		justify-content: center;
		border: none;
		border-radius: 8px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		cursor: pointer;
		transition: all 0.15s;
		z-index: 10;
	}

	.floating-nav:hover:not(:disabled) { background: var(--color-primary-500, #22c55e); }
	.floating-nav:disabled { opacity: 0.2; cursor: not-allowed; }

	.floating-prev { left: 16px; }
	.floating-next { right: 16px; }

	.loading-spinner {
		width: 48px;
		height: 48px;
		border: 3px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-top-color: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		animation: spin 1s linear infinite;
	}

	.loading-state {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 12px;
		text-align: center;
		color: var(--color-surface-text-muted, #94a3b8);
	}

	.loading-state p {
		margin: 0;
		font-size: 14px;
	}

	@keyframes spin { to { transform: rotate(360deg); } }

	.error-message { text-align: center; }
	.error-message p { color: #ef4444; margin-bottom: 16px; }

	.btn {
		display: inline-block;
		padding: 8px 16px;
		background: var(--color-primary-500, #22c55e);
		color: white;
		border-radius: 6px;
		text-decoration: none;
	}

	.right-sidebar {
		position: absolute;
		right: 0;
		top: var(--reader-top-bar-height);
		bottom: 0;
		width: 300px;
		max-width: min(320px, 90vw);
		display: flex;
		flex-direction: column;
		min-height: 0;
		overflow: hidden;
		background: var(--color-surface-base, #0f172a);
		box-shadow: -12px 0 40px rgb(0 0 0 / 0.28);
		border-left: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		transform: translateX(100%);
		transition: transform 0.24s ease-in-out;
		z-index: 120;
	}

	.right-sidebar.open { transform: translateX(0); }

	.settings-content {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		padding: 0 0 calc(24px + env(safe-area-inset-bottom));
		scroll-padding-block: 16px;
	}

	.settings-content:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: -3px; }

	.scope-strip {
		background: color-mix(in srgb, var(--color-surface-overlay) 45%, transparent);
	}

	.scope-actions {
		margin-top: 6px;
		display: flex;
		justify-content: flex-start;
	}

	.cbx-header-meta {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.cbx-slider-stack {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.cbx-sub-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		margin-bottom: 6px;
	}

	.cbx-sub-label {
		font-size: 12px;
		color: var(--color-surface-text-muted);
	}

	.bg-swatch-row {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.bg-swatch-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 34px;
		height: 34px;
		padding: 3px;
		border: 1.5px solid var(--color-surface-border, rgba(55, 65, 81, 0.65));
		border-radius: 8px;
		background: transparent;
		cursor: pointer;
		transition: border-color 0.15s, transform 0.15s;
	}

	.bg-swatch-btn:hover {
		border-color: var(--color-primary-400, #f97316);
	}

	.bg-swatch-btn.active {
		border-color: var(--color-primary-500, #f97316);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-primary-500) 28%, transparent);
	}

	.bg-swatch-dot {
		width: 100%;
		height: 100%;
		border-radius: 5px;
		border: 1px solid rgba(148, 163, 184, 0.25);
	}

	.color-input {
		width: 34px;
		height: 34px;
		padding: 2px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.65));
		border-radius: 8px;
		background: transparent;
		cursor: pointer;
	}

	@media (prefers-reduced-motion: reduce) { .top-nav, .right-sidebar { transition: none; } }

	@media (min-width: 769px) {
		.floating-nav.hide-desktop-arrows { display: none; }
	}

	@media (max-width: 768px) {
		.floating-nav.hide-mobile-arrows { display: none; }
		.cbx-reader {
			--reader-top-bar-height: 56px;
		}

		.top-nav {
			padding: 0 6px;
			column-gap: 6px;
		}

		.nav-left,
		.nav-right {
			gap: 2px;
		}

		.nav-btn {
			width: 40px;
			height: 40px;
		}

		.icon {
			width: 20px;
			height: 20px;
		}

		.icon-lg {
			width: 22px;
			height: 22px;
		}

		.long-strip {
			padding: 0;
		}

		.floating-nav {
			width: 36px;
			height: 56px;
			border-radius: 999px;
		}

		.floating-prev {
			left: 8px;
		}

		.floating-next {
			right: 8px;
		}

		.loading-spinner {
			width: 40px;
			height: 40px;
		}
	}

	@media (max-width: 640px) {
		.nav-center {
			display: none;
		}

		.top-nav {
			grid-template-columns: auto 1fr;
		}

		.nav-right {
			justify-content: flex-end;
		}
	}
</style>
