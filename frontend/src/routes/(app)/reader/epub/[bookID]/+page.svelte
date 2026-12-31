<script lang="ts">
	import ReaderSwitch from '$lib/components/ReaderSwitch.svelte';
	import ReaderTabs from '$lib/components/ReaderTabs.svelte';
	import ReaderClock from '$lib/components/ReaderClock.svelte';
	import ReaderPageStepper from '$lib/components/ReaderPageStepper.svelte';
	import ReaderBookmarkRibbon from '$lib/components/ReaderBookmarkRibbon.svelte';
	import { requireReadableFile, fileResponseError } from '$lib/utils/file-availability';
	import { onMount, onDestroy, tick } from 'svelte';
	import { page } from '$app/stores';
	import { goto } from '$app/navigation';
	import { browser } from '$app/environment';
	import ePub from 'epubjs';
	import { readerSettings, epubThemes, fontFamilies, fontWeightOptions, type EpubReaderSetting } from '$lib/stores/readerSettings';
	import { currentTheme, resolveThemeColors, addCustomTheme, removeCustomTheme, generateId, type FullTheme } from '$lib/stores/theme';
	import ThemePreviewSwatch from '$lib/components/ThemePreviewSwatch.svelte';
	import ReaderProgressTrack from '$lib/components/ReaderProgressTrack.svelte';
	import { getPreferredTextFormat, getReaderRouteKind, normalizeBookFormat } from '$lib/utils/book-formats';
	import { getReaderDisplayTitle } from '$lib/utils/reader-title';
	import { toggleReaderFullscreen } from '$lib/utils/fullscreen';
	import {
		ReadingProgressController,
		readingPositionAsLegacy,
		selectReaderFile,
		withReaderFile,
		type ReaderFile,
		type ReaderMode
	} from '$lib/services/reading-progress';
	import {
		getCachedBook,
		cacheBook,
		isBookCached,
		getCachedProcessedEpub,
		cacheProcessedEpub,
		getCachedEpubLocations,
		cacheEpubLocations
	} from '$lib/stores/bookCache';

	let book = $state<any>(null);
	let readerFiles = $state<any[]>([]);
	let bookFormat = $state('epub');
	let bookLoaded = $state(false);
	let loading = $state(true);
	let error = $state('');
	let epubInstance: any = null;
	let rendition: any = null;
	let paginatedPreloadPromise: Promise<void> | null = null;
	let currentLocation = $state('');
	let currentCfi = $state('');
	let canPrev = $state(false);
	let canNext = $state(false);
	let bookmarks = $state<Array<{ id: number; cfi: string; label: string; created_at: number }>>([]);
	let bookmarkSaving = $state(false);
	let currentChapter = $state('');
	let savedProgress = $state<any>(null);
	let epubToc = $state<any[]>([]);
	let activeFile = $state<ReaderFile | null>(null);
	let progressController: ReadingProgressController | null = null;
	let appTheme = $state<FullTheme | null>(null);
	let closeTasksStarted = false;
	let readerReady = $state(false);
	let showCurrentSection = $state(true);
	let showReaderClock = $state(false);
	let loadedBookKey = '';
	let bookLoadToken = 0;
	let unsubReaderSettings: (() => void) | null = null;
	let scrollPreloadHandler: (() => void) | null = null;
	let scrollPreloadTimeout: ReturnType<typeof setTimeout> | null = null;
	let searchToken = 0;
	let highlightedSearchBlock: HTMLElement | null = null;

	let settings = $state<EpubReaderSetting>({
		fontFamily: 'serif',
		fontSize: 18,
		fontWeight: 400,
		fontStyle: 'normal',
		lineHeight: 1.6,
		letterSpacing: 0,
		paragraphSpacing: 0,
		paragraphIndent: 0,
		justify: true,
		hyphenate: false,
		hyphenationLanguage: 'en',
		maxColumnCount: 1,
		gap: 5,
		theme: 'dark',
		isDark: true,
		flow: 'scrolled',
		maxInlineSize: 680,
		maxBlockSize: 1440,
		margin: 20,
		continuousMaxWidth: 720,
		brightness: 100,
		contrast: 100,
		pageAnimation: 'slide',
		autoAdvance: false,
		autoAdvanceTimer: 0,
		fullscreenLock: false,
		useStandardFullscreen: false,
		autoHideControls: true,
		customCss: '',
		showTextLayer: true,
		originalLayout: false,
		continuousMode: true,
		showImages: true,
		imageSize: 'fit-width',
		imageGrayscale: false
	});

	let continuousContent = $state('');
	let continuousToc = $state<any[]>([]);
	let continuousLoading = $state(false);
	let continuousScrollEl = $state<HTMLElement | null>(null);
	let isRestoringContinuousProgress = $state(false);
	let continuousRestoreSuppressUntil = 0;
	let continuousRestoreTimers: ReturnType<typeof setTimeout>[] = [];
	let isRestoringPaginatedProgress = false;
	let initialProcessing = $state(false);
	let processingMessage = $state('Preparing book...');

	type SidebarTab = 'toc' | 'bookmarks' | 'search';
	let leftSidebarOpen = $state(false);
	let rightSidebarOpen = $state(false);
	let activeSidebarTab = $state<SidebarTab>('toc');
	const readerNavigationTabs = [
		{ id: 'toc', label: 'Table of Contents', iconOnly: true, iconPath: 'M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01' },
		{ id: 'bookmarks', label: 'Bookmarks', iconOnly: true, iconPath: 'M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2Z' },
		{ id: 'search', label: 'Search', iconOnly: true, iconPath: 'M19 11a8 8 0 1 1-16 0a8 8 0 0 1 16 0M21 21l-4.35-4.35' }
	] as const;
	const readerSettingsTabs = [{ id: 'typography', label: 'Typography' }, { id: 'display', label: 'Display' }] as const;
	let activeSettingsTab = $state<'typography' | 'display'>('typography');
	let searchQuery = $state('');
	let searchResults = $state<any[]>([]);
	let currentSearchResult = $state(0);
	let matchCase = $state(false);
	let isSearching = $state(false);
	let isDraggingProgress = $state(false);
	let pendingProgressPercent = $state<number | null>(null);
	let progressPreviewPercent = $state<number | null>(null);
	let progressPreviewSection = $state<number | null>(null);
	let progressBarEl = $state<HTMLElement | null>(null);
	let activeProgressPointerId: number | null = null;
	let currentProgress = $state(0);
	let lastSavedProgress: number | null = null;
	let progressSaveTimer: ReturnType<typeof setTimeout> | null = null;
	let viewportResizeTimeout: ReturnType<typeof setTimeout> | null = null;
	let topBarHideTimeout: ReturnType<typeof setTimeout> | null = null;
	let pendingProgressCfi: string | undefined;
	let lastWheelNavigationAt = 0;
	let lastContinuousScrollTop = 0;
	let preserveChromeAfterSeekUntil = 0;
	let wheelNavigationTarget: Document | null = null;
	let sessionEnded = false;
	let readerPointerStart: { id: number; x: number; y: number } | null = null;
	let readerPointerMoved = false;

	const progress = $derived(currentProgress);
	const canStepPrev = $derived(settings.continuousMode ? currentProgress > 0.05 : canPrev);
	const canStepNext = $derived(settings.continuousMode ? currentProgress < 99.95 : canNext);
	const readerTitle = $derived(getReaderDisplayTitle(book, readerFiles, loading, bookFormat));
	const bookCacheFormat = $derived(activeFile ? `${bookFormat}-${activeFile.id}` : bookFormat);
	const currentBookmarkKey = $derived(
		bookFormat === 'epub' && !settings.continuousMode
			? currentCfi
			: `percent:${currentProgress.toFixed(1)}`
	);
	const activeBookmark = $derived(
		currentBookmarkKey
			? bookmarks.find((entry) => entry.cfi === currentBookmarkKey) ?? null
			: null
	);
	const isBookmarked = $derived(activeBookmark !== null);
	const progressPreviewLabel = $derived(
		progressPreviewPercent !== null
			? progressPreviewSection !== null && epubToc.length > 1
				? `Section ${progressPreviewSection} / ${epubToc.length} • ${Math.round(progressPreviewPercent)}%`
				: `${Math.round(progressPreviewPercent)}%`
			: ''
	);
	const PROGRESS_SAVE_DEBOUNCE_MS = 750;
	const PROGRESS_SAVE_MIN_DELTA = 0.05;
	const TOP_BAR_HIDE_DELAY_MS = 2800;
	const TOP_BAR_SCROLL_DELTA = 12;
	const SEEK_SCROLL_SUPPRESS_MS = 1400;
	let topBarVisible = $state(true);

	const unsubTheme = currentTheme.subscribe(theme => {
		appTheme = theme;
	});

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
				// Ignore invalid referrers and fall back to the book or library route.
			}
		}

		return book?.id ? `/book/${book.id}` : '/library';
	}

	async function responseErrorMessage(response: Response, fallback: string): Promise<string> {
		const text = (await response.text().catch(() => '')).trim();
		if (!text) return fallback;
		try {
			const parsed = JSON.parse(text);
			if (typeof parsed?.error === 'string' && parsed.error.trim()) {
				return parsed.error.trim();
			}
		} catch {
			// Fall through to the raw response body.
		}
		return text;
	}

	function removeInjectedDocumentStyles() {
		if (!browser) return;
		document.getElementById('original-styles')?.remove();
		document.getElementById('pandoc-image-styles')?.remove();
	}

	async function loadBookmarks(bookId: number) {
		try {
			const res = await fetch(`/api/books/${bookId}/bookmarks`, { credentials: 'same-origin' });
			if (res.ok) {
				const data = await res.json();
				bookmarks = Array.isArray(data) ? data : [];
			}
		} catch {
			// Bookmarks are non-fatal if unavailable.
		}
	}

	function resetBookStateForReload() {
		if (progressController && !closeTasksStarted) {
			flushProgressSave();
			void endSession(true);
		}
		progressController?.destroy();
		progressController = null;
		cleanup();
		clearContinuousRestoreTimers();
		if (progressSaveTimer) {
			clearTimeout(progressSaveTimer);
			progressSaveTimer = null;
		}
		removeInjectedDocumentStyles();
		book = null;
		readerFiles = [];
		activeFile = null;
		bookLoaded = false;
		loading = true;
		error = '';
		readerReady = false;
		initialProcessing = false;
		continuousContent = '';
		continuousToc = [];
		epubToc = [];
		bookmarks = [];
		searchResults = [];
		currentSearchResult = 0;
		currentLocation = '';
		currentCfi = '';
		currentChapter = '';
		savedProgress = null;
		currentProgress = 0;
		lastSavedProgress = null;
		pendingProgressCfi = undefined;
		sessionEnded = false;
		closeTasksStarted = false;
	}

	async function loadBookById(bookId: string, routeFormat: string | null = null, routeFileId: string | null = null) {
		const token = ++bookLoadToken;
		const nextKey = `${bookId}:${normalizeBookFormat(routeFormat)}:${routeFileId ?? ''}`;
		if (loadedBookKey && loadedBookKey !== nextKey) {
			resetBookStateForReload();
		}
		loadedBookKey = nextKey;
		try {
			const [bookRes, filesRes] = await Promise.all([
				fetch(`/api/books/${bookId}`, { cache: 'no-store' }),
				fetch(`/api/books/${bookId}/files`, { cache: 'no-store' })
			]);
			if (token !== bookLoadToken) return;
			if (bookRes.ok) {
				book = await bookRes.json();
			} else {
				throw new Error(await fileResponseError(bookRes));
			}
			if (!filesRes.ok) throw new Error(await fileResponseError(filesRes));
			const files = await filesRes.json();
			if (token !== bookLoadToken) return;
			readerFiles = files;
			const requestedFormat = normalizeBookFormat(routeFormat);
			const preferredFormat = getPreferredTextFormat(files);
			bookFormat = requestedFormat && getReaderRouteKind(requestedFormat) === 'epub'
				? requestedFormat
				: preferredFormat || 'epub';
			activeFile = selectReaderFile(files, bookFormat, preferredFormat ? [preferredFormat, 'epub'] : ['epub'], routeFileId);
			requireReadableFile(activeFile);
			void loadBookmarks(book.id);
			await startSession();
			if (token !== bookLoadToken) return;
		} catch (e) {
			if (token !== bookLoadToken) return;
			console.error('Failed to load book:', e);
			error = e instanceof Error ? e.message : 'Failed to load book. Check your connection and try again.';
		} finally {
			if (token === bookLoadToken) {
				loading = false;
				bookLoaded = true;
			}
		}
	}

	onMount(() => {
		unsubReaderSettings = readerSettings.subscribe(s => {
			showCurrentSection = s.showCurrentSection ?? true;
			showReaderClock = Boolean(s.showReaderClock);
			settings = { ...s.epub, theme: s.readerTheme || s.epub.theme };
			applyTheme(settings.theme);
			if (rendition) {
				updateTypographyOverrides();
			}
			if (!settings.autoHideControls) {
				showTopBar();
			}
		});
	});

	function updateShowClock(value: boolean) {
		showReaderClock = value;
		readerSettings.update((s) => ({ ...s, showReaderClock: value }));
		resetTopBarBehavior();
	}

	$effect(() => {
		const bookId = $page.params.bookID;
		const routeFormat = $page.url.searchParams.get('format');
		const routeFileId = $page.url.searchParams.get('file_id');
		const nextKey = `${bookId || ''}:${normalizeBookFormat(routeFormat)}:${routeFileId ?? ''}`;
		if (!browser || !bookId || nextKey === loadedBookKey) return;
		void loadBookById(bookId, routeFormat, routeFileId);
	});

	async function preloadBookContent() {
		if (!book || !book.id) return false;
		
		if (isBookCached(book.id, bookCacheFormat)) {
			const cached = getCachedBook(book.id, bookCacheFormat);
			if (cached) {
				continuousContent = cached;
				await tick();
				applyContinuousContentStyles();
				await loadContinuousToc();
				await restoreContinuousProgress();
				resetTopBarBehavior();
				return true;
			}
		}
		
		initialProcessing = true;
		processingMessage = 'Extracting text content...';
		
		try {
			const res = await fetch(withReaderFile(`/api/books/${book.id}/continuous?format=${encodeURIComponent(bookFormat)}`, activeFile));
			if (res.ok) {
				const content = await res.text();
				if (!content.trim()) {
					error = 'The converted reader content was empty.';
					return false;
				}
				continuousContent = content;
				cacheBook(book.id, content, bookCacheFormat);
				processingMessage = 'Applying styles...';
				await tick();
				applyContinuousContentStyles();
				await loadContinuousToc();
				await restoreContinuousProgress();
				return true;
			} else {
				error = await responseErrorMessage(res, 'Failed to load reader content.');
			}
		} catch (e) {
			console.error('Failed to preload content:', e);
			error = 'Failed to load reader content.';
		} finally {
			initialProcessing = false;
		}
		return false;
	}

	async function startSession() {
		if (!book?.id || !activeFile) return;
		const mode: ReaderMode = bookFormat === 'epub' && !settings.continuousMode ? 'epub_paginated' : 'continuous_text';
		progressController?.destroy();
		progressController = new ReadingProgressController({
			bookId: book.id,
			file: activeFile,
			channel: 'standard',
			readerMode: mode
		});
		const position = await progressController.start();
		savedProgress = readingPositionAsLegacy(position, mode);
		if (typeof savedProgress?.percent === 'number') {
			setCurrentProgress(savedProgress.percent);
			lastSavedProgress = currentProgress;
		}
		progressController.startPeriodicCheckpoint(() => {
			if (!readerReady || isRestoringContinuousProgress || isRestoringPaginatedProgress) return null;
			const paginated = bookFormat === 'epub' && !settings.continuousMode;
			return {
				readerMode: paginated ? 'epub_paginated' : 'continuous_text',
				percent: currentProgress,
				locator: paginated && currentCfi
					? { type: 'epub_cfi', cfi: currentCfi }
					: captureContinuousTextAnchor(),
				reachedEnd: paginated
					? !canNext && currentProgress >= 99.999
					: !!continuousScrollEl && continuousScrollEl.scrollTop + continuousScrollEl.clientHeight >= continuousScrollEl.scrollHeight - 2
			};
		});
	}

	async function endSession(keepalive = false, _timeoutMs = 0) {
		if (sessionEnded || !progressController) return;
		sessionEnded = true;
		await progressController.end(keepalive);
	}

	onDestroy(() => {
		if (!closeTasksStarted) {
			flushProgressSave();
			void endSession(true);
		}
		clearTopBarHideTimeout();
		clearContinuousRestoreTimers();
		removeInjectedDocumentStyles();
		unsubReaderSettings?.();
		unsubTheme();
		progressController?.destroy();
	});

	function startCloseBackgroundTasks(defer = false) {
		if (closeTasksStarted) return;
		closeTasksStarted = true;
		if (progressSaveTimer) {
			clearTimeout(progressSaveTimer);
			progressSaveTimer = null;
		}
		const cfi = pendingProgressCfi;
		pendingProgressCfi = undefined;
		const run = () => {
			void saveProgressNow(cfi);
			void endSession(true);
		};
		if (defer) {
			setTimeout(run, 0);
			return;
		}
		run();
	}

	function closeReader(e?: Event) {
		e?.preventDefault();
		const targetUrl = getReaderReturnUrl();
		startCloseBackgroundTasks(true);
		void goto(targetUrl, { replaceState: true });
	}

	function clearTopBarHideTimeout() {
		if (topBarHideTimeout) {
			clearTimeout(topBarHideTimeout);
			topBarHideTimeout = null;
		}
	}

	function clearContinuousRestoreTimers() {
		continuousRestoreTimers.forEach((timer) => clearTimeout(timer));
		continuousRestoreTimers = [];
	}

	function controlsNeedToStayVisible() {
		return (
			loading ||
			initialProcessing ||
			error.length > 0 ||
			leftSidebarOpen ||
			rightSidebarOpen ||
			isSearching ||
			isDraggingProgress ||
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
			showTopBar(false);
		}
	}

	function scheduleTopBarAutoHide() {
		clearTopBarHideTimeout();
		if (controlsNeedToStayVisible() || settings.continuousMode) return;
		topBarHideTimeout = setTimeout(() => {
			if (!controlsNeedToStayVisible()) {
				topBarVisible = false;
			}
		}, TOP_BAR_HIDE_DELAY_MS);
	}

	function resetTopBarBehavior() {
		showTopBar();
		if (!settings.continuousMode) {
			scheduleTopBarAutoHide();
		}
	}

	function preserveChromeAfterSeek() {
		preserveChromeAfterSeekUntil = performance.now() + SEEK_SCROLL_SUPPRESS_MS;
		showTopBar(false);
	}

	function isReaderCenterTap(e: PointerEvent, surface: HTMLElement) {
		const rect = surface.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) return false;

		const xRatio = (e.clientX - rect.left) / rect.width;
		const yRatio = (e.clientY - rect.top) / rect.height;

		return xRatio > 0.28 && xRatio < 0.72 && yRatio > 0.12 && yRatio < 0.88;
	}

	function handleReaderPointerDown(e: PointerEvent) {
		if (!e.isPrimary) return;
		readerPointerStart = { id: e.pointerId, x: e.clientX, y: e.clientY };
		readerPointerMoved = false;
	}

	function resetReaderPointerTracking() {
		readerPointerStart = null;
		readerPointerMoved = false;
	}

	function handleReaderPointerMove(e: PointerEvent) {
		if (readerPointerStart) {
			const dx = e.clientX - readerPointerStart.x;
			const dy = e.clientY - readerPointerStart.y;
			if (Math.hypot(dx, dy) > 10) {
				readerPointerMoved = true;
			}
		}

	}

	function handleReaderPointerUp(e: PointerEvent) {
		const pointerStart = readerPointerStart;
		const pointerMoved = readerPointerMoved;
		resetReaderPointerTracking();

		if (controlsNeedToStayVisible()) return;
		const target = e.target as Element | null;
		if (target?.closest('a[href], input, textarea, select, [contenteditable="true"], .top-nav, .reader-bookmark-ribbon, .left-sidebar, .right-sidebar, .progress-bar, .reader-progress, .tap-zone, .center-reveal-zone')) {
			return;
		}
		if (pointerStart && pointerStart.id !== e.pointerId) return;
		if (pointerMoved) return;
		if (isReaderCenterTap(e, e.currentTarget as HTMLElement)) {
			toggleTopBarFromCenterTap();
		}
	}

	function handleReaderPointerCancel() {
		resetReaderPointerTracking();
	}

	function getReaderTheme(themeId: string | null) {
		return resolveThemeColors(
			themeId,
			epubThemes,
			appTheme?.appearance.customThemes ?? [],
			epubThemes[0]
				? { foreground: epubThemes[0].text, background: epubThemes[0].bg }
				: { foreground: '#e5e7eb', background: '#111111' }
		);
	}

	function applyTheme(themeId: string) {
		const theme = getReaderTheme(themeId);
		const readerEl = document.getElementById('epub-container');
		if (readerEl) {
			readerEl.style.backgroundColor = theme.background;
		}
		if (settings.continuousMode && continuousContent) {
			applyContinuousContentStyles();
		}
	}

	function getFontFamily(fontId: string): string {
		const font = fontFamilies.find(f => f.id === fontId);
		return font ? font.family : 'Georgia, serif';
	}

	function getPagedContainerWidth() {
		const container = document.getElementById('epub-container');
		return Math.max(320, Math.min(680, container?.clientWidth ?? 680));
	}

	function updateThemeOverrides() {
		if (!rendition) return;
		const theme = getReaderTheme(settings.theme);
		rendition.themes.override("background-color", theme.background);
		rendition.themes.override("color", theme.foreground);
	}

	function hideBookScrollbars(contents: { document: Document }) {
		const doc = contents.document;
		if (doc.getElementById('reader-scrollbars')) return;
		const style = doc.createElement('style');
		style.id = 'reader-scrollbars';
		style.textContent = 'html,body { scrollbar-width:none !important; } html::-webkit-scrollbar,body::-webkit-scrollbar { display:none !important; }';
		doc.head.appendChild(style);
	}

	function injectCssOverride() {
		if (!rendition) return;
		setTimeout(() => {
			const iframe = document.querySelector('#epub-container iframe') as HTMLIFrameElement;
			if (!iframe) return;
			const doc = iframe.contentDocument || iframe.contentWindow?.document;
			if (!doc) return;

			let styleEl = doc.getElementById('custom-css-override');
			if (!styleEl) {
				styleEl = doc.createElement('style');
				styleEl.id = 'custom-css-override';
				doc.head.appendChild(styleEl);
			}

			if (settings.originalLayout) {
				styleEl.textContent = '';
				if (settings.continuousMode) {
					void loadOriginalStyles();
				} else {
					document.getElementById('original-styles')?.remove();
				}
				return;
			}
			document.getElementById('original-styles')?.remove();

			const theme = getReaderTheme(settings.theme);
			const fontFamily = getFontFamily(settings.fontFamily);
			const margin = settings.margin;
			const colCount = settings.maxColumnCount;
			const containerWidth = getPagedContainerWidth();
			const columnWidth = colCount > 1 ? Math.floor((containerWidth - margin * 2) / colCount) : containerWidth;
			const gutter = colCount > 1 ? margin * 2 : 0;

			styleEl.textContent = `
			/* CSS Reset - Override epub CSS */
			html, body, body * {
				column-count: none !important;
				column-width: auto !important;
				columns: none !important;
				-webkit-column-count: none !important;
				-webkit-column-width: auto !important;
				-webkit-columns: none !important;
				column-fill: auto !important;
			}
			/* Apply our typography and theme */
			html, body {
				background-color: ${theme.background} !important;
				color: ${theme.foreground} !important;
				font-family: ${fontFamily} !important;
				font-size: ${settings.fontSize}px !important;
				line-height: ${settings.lineHeight} !important;
				font-weight: ${settings.fontWeight} !important;
				font-style: ${settings.fontStyle} !important;
				letter-spacing: ${settings.letterSpacing}em !important;
				-webkit-hyphens: ${settings.hyphenate ? 'auto' : 'none'} !important;
				hyphens: ${settings.hyphenate ? 'auto' : 'none'} !important;
				padding-left: ${margin}px !important;
				padding-right: ${margin}px !important;
				box-sizing: border-box !important;
			}
			body * {
				font-family: inherit !important;
				line-height: inherit !important;
				letter-spacing: inherit !important;
				max-width: 100% !important;
				background-color: transparent !important;
				color: ${theme.foreground} !important;
			}
			p, li, dd, blockquote {
				font-size: ${settings.fontSize}px !important;
				font-weight: ${settings.fontWeight} !important;
				font-style: ${settings.fontStyle} !important;
				${settings.justify ? 'text-align: justify !important;' : ''}
			}
			/* Paragraph spacing */
			p {
				margin-bottom: ${settings.paragraphSpacing}px !important;
				text-indent: ${settings.paragraphIndent}px !important;
			}
			/* Column layout for multi-column */
			body {
				column-count: ${colCount} !important;
				column-width: ${colCount > 1 ? columnWidth + 'px' : 'auto'} !important;
				column-gap: ${gutter}px !important;
				-webkit-column-count: ${colCount} !important;
				-webkit-column-width: ${colCount > 1 ? columnWidth + 'px' : 'auto'} !important;
				-webkit-column-gap: ${gutter}px !important;
				column-fill: auto !important;
			}
			/* Images */
			img {
				${settings.showImages === false ? 'display: none !important;' : 'max-width: 100% !important; height: auto !important; display: block !important; margin: 0 auto !important;'}
			}
			`;
		}, 50);
	}

	function applyContinuousContentStyles() {
		const container = document.getElementById('continuous-container');
		const content = document.querySelector('.continuous-content') as HTMLElement;
		if (!content) return;

		const theme = getReaderTheme(settings.theme);
		const fontFamily = getFontFamily(settings.fontFamily);
		const maxWidth = settings.continuousMaxWidth;
		const brightness = settings.brightness;
		const contrast = settings.contrast;

		if (container) {
			container.style.backgroundColor = theme.background;
			container.style.filter = `brightness(${brightness}%) contrast(${contrast}%)`;
		}

		content.style.fontFamily = fontFamily;
		content.style.fontSize = settings.fontSize + 'px';
		content.style.lineHeight = settings.lineHeight.toString();
		content.style.letterSpacing = settings.letterSpacing + 'em';
		content.style.fontWeight = settings.fontWeight.toString();
		content.style.fontStyle = settings.fontStyle;
		content.style.textAlign = settings.justify ? 'justify' : 'left';
		content.style.color = theme.foreground;
		content.style.backgroundColor = theme.background;
		content.style.maxWidth = maxWidth + 'px';
		content.style.margin = '0 auto';
		content.style.padding = `0 ${settings.margin}px`;

		// Apply image styles via injected CSS
		applyImageStyles();
	}

	function applyImageStyles() {
		let styleEl = document.getElementById('pandoc-image-styles') as HTMLStyleElement | null;
		if (!styleEl) {
			styleEl = document.createElement('style');
			styleEl.id = 'pandoc-image-styles';
			document.head.appendChild(styleEl);
		}

		if (!settings.showImages) {
			styleEl.textContent = `.continuous-content img { display: none !important; }`;
			return;
		}

		const grayscale = settings.imageGrayscale ? 'grayscale(100%)' : 'none';
		let sizeCss = '';
		if (settings.imageSize === 'fit-width') {
			sizeCss = `max-width: 100% !important; width: auto !important; height: auto !important;`;
		} else if (settings.imageSize === 'fit-page') {
			sizeCss = `max-width: 100% !important; max-height: 80vh !important; width: auto !important; height: auto !important; object-fit: contain !important;`;
		} else {
			sizeCss = `max-width: none !important; width: auto !important; height: auto !important;`;
		}

		styleEl.textContent = `
			.continuous-content img {
				display: block !important;
				margin: 1em auto !important;
				filter: ${grayscale} !important;
				${sizeCss}
			}
		`;
	}

	function scopeOriginalBookCss(css: string): string {
		const sanitized = css.replace(/(^|[}\s,])(html|body)(?=[\s.{:#,[])/gim, '$1.continuous-content');
		return `@scope (.continuous-content) {\n${sanitized}\n}`;
	}

	async function loadOriginalStyles() {
		if (!book?.id) return;
		try {
			const response = await fetch(withReaderFile(`/api/books/${book.id}/continuous/styles?format=${encodeURIComponent(bookFormat)}`, activeFile));
			if (response.ok) {
				const css = scopeOriginalBookCss(await response.text());
				const originalStyleEl = document.getElementById('original-styles');
				if (!originalStyleEl) {
					const newStyleEl = document.createElement('style');
					newStyleEl.id = 'original-styles';
					newStyleEl.textContent = css;
					document.head.appendChild(newStyleEl);
				} else {
					originalStyleEl.textContent = css;
				}
			}
		} catch (error) {
			console.warn('Failed to load original styles:', error);
		}
	}

	function updateTypographyOverrides() {
		if (!rendition) return;
		if (!settings.originalLayout) {
			injectCssOverride();
			return;
		}
		if (settings.continuousMode && continuousContent) {
			applyContinuousContentStyles();
			return;
		}
		rendition.themes.fontSize(settings.fontSize + 'px');
		const fontFamily = getFontFamily(settings.fontFamily);
		rendition.themes.font(fontFamily);
		rendition.themes.override('font-family', fontFamily);
		rendition.themes.override('line-height', settings.lineHeight.toString());
		rendition.themes.override('font-weight', settings.fontWeight.toString());
		rendition.themes.override('font-style', settings.fontStyle);
		if (settings.justify) {
			rendition.themes.override('text-align', 'justify');
		}
		rendition.themes.override('-webkit-hyphens', settings.hyphenate ? 'auto' : 'none');
		rendition.themes.override('hyphens', settings.hyphenate ? 'auto' : 'none');
		rendition.themes.override('letter-spacing', settings.letterSpacing + 'em');
		rendition.themes.override('margin-bottom', settings.paragraphSpacing + 'px');
		rendition.themes.override('text-indent', settings.paragraphIndent + 'px');

		const margin = settings.margin;
		const containerWidth = getPagedContainerWidth();
		const totalGutter = margin * 2;
		const columnWidth = settings.maxColumnCount > 1
			? Math.floor((containerWidth - totalGutter) / settings.maxColumnCount)
			: null;
		rendition.themes.default({
			body: {
				padding: `0 ${margin}px`,
				'column-width': columnWidth ? `${columnWidth}px` : 'auto',
				'column-count': settings.maxColumnCount > 1 ? String(settings.maxColumnCount) : 'auto',
				'column-gap': settings.maxColumnCount > 1 ? `${totalGutter}px` : '0px',
				'column-fill': 'auto'
			},
			img: settings.showImages === false
				? { display: 'none' }
				: {
					'max-width': '100%',
					height: 'auto',
					display: 'block',
					margin: '0 auto'
				}
		});
	}

	function addReaderTheme() {
		const name = window.prompt('Theme name');
		if (!name?.trim()) return;
		const foreground = window.prompt('Font color', '#cdd6f4') || '#cdd6f4';
		const background = window.prompt('Background color', '#1e1e2e') || '#1e1e2e';
		const id = generateId();
		addCustomTheme({ id, name: name.trim(), foreground, background });
		void updateSetting('theme', id);
	}

	function deleteReaderTheme(themeId: string, themeName: string) {
		if (!confirm(`Remove ${themeName}?`)) return;
		removeCustomTheme(themeId);
		if (settings.theme === themeId) {
			void updateSetting('theme', 'catppuccin');
		}
	}

	async function updateSetting(key: string, value: any) {
		settings = { ...settings, [key]: value };
		if (key === 'theme') {
			readerSettings.updateReaderTheme(value);
		} else {
			readerSettings.updateEpub({ [key]: value });
		}

		if (key === 'theme') {
			applyTheme(value);
			updateThemeOverrides();
		} else if (['fontFamily', 'fontSize', 'lineHeight', 'justify', 'hyphenate', 'maxInlineSize', 'maxBlockSize', 'margin', 'letterSpacing', 'fontWeight', 'fontStyle', 'paragraphSpacing', 'paragraphIndent'].includes(key)) {
			updateTypographyOverrides();
			if (settings.continuousMode) {
				applyContinuousContentStyles();
			}
		} else if (key === 'brightness' || key === 'contrast') {
			applyVisualFilters();
			if (settings.continuousMode) {
				applyContinuousContentStyles();
			}
		} else if (key === 'maxColumnCount' || key === 'margin') {
			updateTypographyOverrides();
			injectCssOverride();
			if (settings.continuousMode) {
				applyContinuousContentStyles();
			}
		} else if (key === 'originalLayout') {
			if (value) {
				if (settings.continuousMode) void loadOriginalStyles();
			} else {
				document.getElementById('original-styles')?.remove();
			}
			injectCssOverride();
		} else if (key === 'continuousMode') {
			if (value === true) {
				cleanupRenditionOnly();
				if (continuousContent) {
					await tick();
					applyContinuousContentStyles();
					await restoreContinuousProgress();
				} else {
					loadContinuousContent();
				}
			} else {
				initReader();
			}
		} else if (key === 'showImages' || key === 'imageSize' || key === 'imageGrayscale') {
			applyImageStyles();
			if (!settings.continuousMode && rendition) {
				updateTypographyOverrides();
			}
		} else if (key === 'flow' && rendition) {
			await reinitializeRendition();
		} else if (settings.continuousMode && continuousContent) {
			applyContinuousContentStyles();
		}

		resetTopBarBehavior();
	}

	function applyVisualFilters() {
		const readerEl = document.getElementById('epub-container');
		if (readerEl) {
			readerEl.style.filter = `brightness(${settings.brightness}%) contrast(${settings.contrast}%)`;
		}
	}

	function toggleLeftSidebar() {
		if (rightSidebarOpen) {
			rightSidebarOpen = false;
		}
		leftSidebarOpen = !leftSidebarOpen;
		resetTopBarBehavior();
	}

	function toggleRightSidebar() {
		if (leftSidebarOpen) {
			leftSidebarOpen = false;
			rightSidebarOpen = true;
		} else {
			rightSidebarOpen = !rightSidebarOpen;
		}
		resetTopBarBehavior();
	}

	async function toggleBookmark() {
		if (!book?.id || bookmarkSaving) return;
		const key = currentBookmarkKey;
		if (!key) return;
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
				const pctLabel = `${Math.round(currentProgress)}%`;
				const label = currentChapter ? `${currentChapter} (${pctLabel})` : `Location ${pctLabel}`;
				const res = await fetch(`/api/books/${book.id}/bookmarks`, {
					method: 'POST',
					credentials: 'same-origin',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({
						file_id: activeFile?.id,
						cfi: key,
						label
					})
				});
				if (res.ok) {
					const created = await res.json();
					bookmarks = [{ id: created.id, cfi: key, label, created_at: Math.floor(Date.now() / 1000) }, ...bookmarks];
				}
			}
		} catch (e) {
			console.warn('Failed to toggle bookmark:', e);
		} finally {
			bookmarkSaving = false;
			resetTopBarBehavior();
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
			console.warn('Failed to delete bookmark:', e);
		}
	}

	function jumpToBookmark(bookmark: { cfi: string; label: string }) {
		if (bookmark.cfi.startsWith('percent:')) {
			const pct = Number(bookmark.cfi.slice('percent:'.length));
			if (Number.isFinite(pct)) {
				if (settings.continuousMode && continuousScrollEl) {
					const maxScroll = continuousScrollEl.scrollHeight - continuousScrollEl.clientHeight;
					if (maxScroll > 0) {
						continuousScrollEl.scrollTop = (Math.max(0, Math.min(100, pct)) / 100) * maxScroll;
					}
				} else if (rendition) {
					jumpToPaginatedPercent(pct);
				}
			}
		} else if (!settings.continuousMode && rendition) {
			void rendition.display(bookmark.cfi);
		} else if (settings.continuousMode && bookFormat === 'epub') {
			void updateSetting('continuousMode', false).then(() => {
				if (rendition) void rendition.display(bookmark.cfi);
			});
		}
		leftSidebarOpen = false;
		resetTopBarBehavior();
	}

	function detachScrollPreload() {
		if (scrollPreloadTimeout) {
			clearTimeout(scrollPreloadTimeout);
			scrollPreloadTimeout = null;
		}
		if (scrollPreloadHandler) {
			document.getElementById('epub-container')?.removeEventListener('scroll', scrollPreloadHandler);
			scrollPreloadHandler = null;
		}
	}

	function cleanup() {
		detachWheelNavigationTarget();
		detachScrollPreload();
		clearTopBarHideTimeout();
		if (rendition) {
			rendition.destroy();
			rendition = null;
		}
		if (epubInstance) {
			epubInstance.destroy();
			epubInstance = null;
		}
	}

	function cleanupRenditionOnly() {
		detachWheelNavigationTarget();
		detachScrollPreload();
		if (rendition) {
			rendition.destroy();
			rendition = null;
		}
	}

	function updateNavState() {
		if (!rendition) return;
		const location = rendition.location;
		if (!location) {
			canPrev = false;
			canNext = false;
			return;
		}
		canPrev = location.atStart !== undefined ? !location.atStart : Boolean(location.start);
		canNext = location.atEnd !== undefined
			? !location.atEnd
			: Boolean(epubInstance?.spine && location.start && location.start.index < epubInstance.spine.length - 1);
	}

	async function goNext() {
		if (settings.continuousMode && continuousScrollEl) {
			const step = Math.max(120, Math.round(continuousScrollEl.clientHeight * 0.85));
			continuousScrollEl.scrollBy({ top: step, behavior: 'smooth' });
			showTopBar(false);
			return;
		}
		if (rendition) {
			await rendition.next();
			updateNavState();
		}
	}

	async function goPrev() {
		if (settings.continuousMode && continuousScrollEl) {
			const step = Math.max(120, Math.round(continuousScrollEl.clientHeight * 0.85));
			continuousScrollEl.scrollBy({ top: -step, behavior: 'smooth' });
			showTopBar(false);
			return;
		}
		if (rendition) {
			await rendition.prev();
			updateNavState();
		}
	}

	function jumpToPaginatedPercent(percent: number) {
		if (!rendition || !epubInstance) return;
		const clamped = Math.max(0, Math.min(100, percent));
		if (epubInstance.locations && epubInstance.locations.total > 0) {
			const cfi = epubInstance.locations.cfiFromPercentage(clamped / 100);
			if (cfi) {
				void rendition.display(cfi);
				return;
			}
		}
		const spineLength = epubInstance.spine?.length ?? 0;
		if (spineLength > 0) {
			const spineIndex = Math.min(spineLength - 1, Math.floor((clamped / 100) * spineLength));
			void rendition.display(spineIndex);
		}
	}

	function findTocChapterLabel(items: any[] | undefined, href: string): string {
		if (!items?.length || !href) return '';
		const cleanTarget = href.split('#')[0];
		for (const item of items) {
			const itemHref = typeof item?.href === 'string' ? item.href.split('#')[0] : '';
			if (itemHref && (itemHref === cleanTarget || cleanTarget.endsWith(`/${itemHref}`) || itemHref.endsWith(`/${cleanTarget}`))) {
				return (item.label || '').trim();
			}
			const nested = findTocChapterLabel(item?.subitems || item?.children, href);
			if (nested) return nested;
		}
		return '';
	}

	function normalizeTocText(value: string) {
		return value.replace(/\s+/g, ' ').trim().toLowerCase();
	}

	function findContinuousTocTarget(item: any): HTMLElement | null {
		if (!continuousScrollEl) return null;

		const ids = [
			item.id,
			item.href?.includes('#') ? item.href.split('#').pop() : null
		].filter((value): value is string => typeof value === 'string' && value.trim().length > 0);

		for (const id of ids) {
			const escaped = CSS.escape(id);
			const direct = continuousScrollEl.querySelector<HTMLElement>(`#${escaped}, a[name="${escaped}"]`);
			if (direct) return direct;

			const suffixMatch = Array.from(continuousScrollEl.querySelectorAll<HTMLElement>('[id], a[name]'))
				.find((el) => el.id.endsWith(id) || el.getAttribute('name')?.endsWith(id));
			if (suffixMatch) return suffixMatch;
		}

		const label = normalizeTocText(item.label || '');
		if (!label) return null;

		return Array.from(continuousScrollEl.querySelectorAll<HTMLElement>('h1, h2, h3, h4, h5, h6, [role="heading"]'))
			.find((el) => normalizeTocText(el.textContent || '') === label) || null;
	}

	function scrollContinuousToTarget(target: HTMLElement) {
		if (!continuousScrollEl) return;
		const containerRect = continuousScrollEl.getBoundingClientRect();
		const targetRect = target.getBoundingClientRect();
		const nextTop = Math.max(0, continuousScrollEl.scrollTop + targetRect.top - containerRect.top - 16);
		continuousScrollEl.scrollTo({ top: nextTop, behavior: 'smooth' });
	}

	function goToTocItem(item: any) {
		currentChapter = item.label || currentChapter;
		if (settings.continuousMode) {
			const target = findContinuousTocTarget(item);
			if (target) {
				scrollContinuousToTarget(target);
			}
			resetTopBarBehavior();
			return;
		}
		if (rendition && item.href) {
			resetTopBarBehavior();
			rendition.display(item.href);
		}
	}

	function handleContinuousContentClick(event: MouseEvent) {
		if (!continuousScrollEl) return;
		const link = (event.target as Element | null)?.closest('a[href]') as HTMLAnchorElement | null;
		if (!link || !continuousScrollEl.contains(link)) return;

		const rawHref = (link.getAttribute('href') || '').trim();
		if (!rawHref) return;

		const lower = rawHref.toLowerCase();
		if (lower.startsWith('http://') || lower.startsWith('https://')) {
			event.preventDefault();
			window.open(rawHref, '_blank', 'noopener,noreferrer');
			return;
		}
		if (lower.startsWith('mailto:') || lower.startsWith('tel:')) {
			return;
		}

		// Handle in-book anchors (#id, #spine-section-N) as well as legacy cached
		// /api/books/{id}/continuous/media/*.html#id or relative *.xhtml links.
		const hashIndex = rawHref.indexOf('#');
		const pathPart = (hashIndex >= 0 ? rawHref.slice(0, hashIndex) : rawHref).split('?')[0].toLowerCase();
		const isInternalDocLink =
			rawHref.startsWith('#') ||
			pathPart.includes('/continuous/media/') ||
			pathPart.endsWith('.html') ||
			pathPart.endsWith('.htm') ||
			pathPart.endsWith('.xhtml') ||
			pathPart.endsWith('.xml');

		if (!isInternalDocLink) return;

		event.preventDefault();
		event.stopPropagation();

		let fragment = hashIndex >= 0 ? rawHref.slice(hashIndex + 1).trim() : '';
		if (fragment) {
			try {
				fragment = decodeURIComponent(fragment);
			} catch {
				// Keep raw fragment if not valid percent-encoding.
			}
		}

		const target = findContinuousTocTarget({
			id: fragment || undefined,
			href: fragment ? `#${fragment}` : rawHref,
			label: (link.textContent || '').trim()
		});
		if (target) {
			scrollContinuousToTarget(target);
			preserveChromeAfterSeek();
		}
	}

	$effect(() => {
		const el = continuousScrollEl;
		if (!el) return;
		el.addEventListener('click', handleContinuousContentClick);
		return () => el.removeEventListener('click', handleContinuousContentClick);
	});

	function getProgressPercentageFromClientX(clientX: number) {
		if (!progressBarEl) return null;
		const track = progressBarEl.querySelector('.reader-progress-track') ?? progressBarEl;
		const rect = track.getBoundingClientRect();
		if (rect.width <= 0) return null;
		const x = clientX - rect.left;
		return Math.max(0, Math.min(1, x / rect.width));
	}

	function updateProgressDrag(clientX: number) {
		const percentage = getProgressPercentageFromClientX(clientX);
		if (percentage === null) return;

		if (settings.continuousMode && continuousScrollEl) {
			const scrollHeight = continuousScrollEl.scrollHeight - continuousScrollEl.clientHeight;
			if (scrollHeight > 0) {
				continuousScrollEl.scrollTop = percentage * scrollHeight;
			}
		} else {
			pendingProgressPercent = percentage * 100;
		}
	}

	function updateProgressPreview(clientX: number) {
		const percentage = getProgressPercentageFromClientX(clientX);
		if (percentage === null) return;

		progressPreviewPercent = percentage * 100;
		if (!settings.continuousMode && epubToc.length > 1) {
			progressPreviewSection = Math.max(1, Math.min(epubToc.length, Math.round(percentage * epubToc.length)));
		} else {
			progressPreviewSection = null;
		}
	}

	function clearProgressPreview() {
		if (!isDraggingProgress) {
			progressPreviewPercent = null;
			progressPreviewSection = null;
		}
	}

	function handleProgressPointerDown(e: PointerEvent) {
		e.preventDefault();
		e.stopPropagation();
		showTopBar(false);
		isDraggingProgress = true;
		pendingProgressPercent = null;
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
		const targetPercent = pendingProgressPercent;

		if (e && activeProgressPointerId !== null) {
			(e.currentTarget as HTMLElement).releasePointerCapture?.(activeProgressPointerId);
		}

		isDraggingProgress = false;
		activeProgressPointerId = null;
		pendingProgressPercent = null;
		progressPreviewPercent = null;
		progressPreviewSection = null;

		if (targetPercent !== null) {
			jumpToPaginatedPercent(targetPercent);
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
		pendingProgressPercent = null;
		progressPreviewPercent = null;
		progressPreviewSection = null;
	}

	function handleProgressPointerUp(e: PointerEvent) {
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;
		e.preventDefault();
		e.stopPropagation();
		finishProgressPointer(e);
		preserveChromeAfterSeek();
	}

	function handleProgressPointerCancel(e: PointerEvent) {
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;
		cancelProgressPointer(e);
	}

	function resetInterruptedGestureState() {
		cancelProgressPointer();
		resetReaderPointerTracking();
		preserveChromeAfterSeekUntil = 0;
	}

	function handleProgressBarKeydown(e: KeyboardEvent) {
		if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') {
			e.preventDefault();
			goPrev();
			preserveChromeAfterSeek();
		} else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
			e.preventDefault();
			goNext();
			preserveChromeAfterSeek();
		}
	}

	function isEditableKeyboardTarget(target: EventTarget | null): boolean {
		if (!(target instanceof HTMLElement)) return false;
		if (target.isContentEditable) return true;
		return Boolean(target.closest('input, textarea, select, [contenteditable="true"]'));
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			if (rightSidebarOpen) {
				rightSidebarOpen = false;
			} else if (leftSidebarOpen) {
				leftSidebarOpen = false;
			} else {
				void closeReader();
			}
			return;
		}
		if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
			e.preventDefault();
			resetTopBarBehavior();
			activeSidebarTab = 'search';
			leftSidebarOpen = true;
			rightSidebarOpen = false;
			return;
		}
		if (isEditableKeyboardTarget(e.target)) return;
		if (e.key === 'b' || e.key === 'B') {
			void toggleBookmark();
			return;
		}
		if (settings.continuousMode) return;
		if (e.key === 'ArrowRight' || e.key === ' ') {
			e.preventDefault();
			void goNext();
		} else if (e.key === 'ArrowLeft') {
			e.preventDefault();
			void goPrev();
		}
	}

	function shouldIgnoreWheelNavigation(target: EventTarget | null) {
		if (!(target instanceof Element)) return false;
		return !!target.closest('input, textarea, select, [contenteditable="true"], .left-sidebar, .right-sidebar');
	}

	function handleWheelNavigation(e: WheelEvent) {
		if (settings.continuousMode || shouldIgnoreWheelNavigation(e.target)) return;

		const dominantDelta = Math.abs(e.deltaY) >= Math.abs(e.deltaX) ? e.deltaY : e.deltaX;
		if (Math.abs(dominantDelta) < 12) return;

		const now = performance.now();
		if (now - lastWheelNavigationAt < 220) {
			e.preventDefault();
			return;
		}

		e.preventDefault();
		lastWheelNavigationAt = now;
		resetTopBarBehavior();

		if (dominantDelta > 0) {
			goNext();
		} else {
			goPrev();
		}
	}

	function detachWheelNavigationTarget() {
		if (!wheelNavigationTarget) return;
		wheelNavigationTarget.removeEventListener('wheel', handleWheelNavigation);
		wheelNavigationTarget = null;
	}

	function attachWheelNavigationTarget(view?: any) {
		if (!rendition || settings.continuousMode) return;

		const doc =
			view?.document ||
			view?.contents?.document ||
			view?.contents?.contentDocument ||
			(document.querySelector('#epub-container iframe') as HTMLIFrameElement | null)?.contentDocument ||
			null;

		if (!doc || doc === wheelNavigationTarget) return;

		detachWheelNavigationTarget();
		doc.addEventListener('wheel', handleWheelNavigation, { passive: false });
		wheelNavigationTarget = doc;
	}

	function toggleFullscreen() {
		toggleReaderFullscreen(settings.useStandardFullscreen).catch(console.error);
	}

	async function performSearch() {
		const query = searchQuery.trim();
		const token = ++searchToken;
		if (!query) {
			searchResults = [];
			currentSearchResult = 0;
			return;
		}
		isSearching = true;
		searchResults = [];
		currentSearchResult = 0;

		try {
			const results: Array<{ mode: 'continuous' | 'paginated'; excerpt: string; cfi?: string; blockIndex?: number }> = [];
			if (settings.continuousMode) {
				const blocks = continuousTextBlocks();
				const needle = matchCase ? query : query.toLowerCase();
				for (let blockIndex = 0; blockIndex < blocks.length && results.length < 50; blockIndex++) {
					const rawText = (blocks[blockIndex].textContent ?? '').replace(/\s+/g, ' ').trim();
					if (!rawText) continue;
					const haystack = matchCase ? rawText : rawText.toLowerCase();
					let matchPos = haystack.indexOf(needle);
					while (matchPos !== -1 && results.length < 50) {
						const start = Math.max(0, matchPos - 40);
						const end = Math.min(rawText.length, matchPos + query.length + 60);
						const prefix = start > 0 ? '…' : '';
						const suffix = end < rawText.length ? '…' : '';
						results.push({
							mode: 'continuous',
							blockIndex,
							excerpt: `${prefix}${rawText.slice(start, end)}${suffix}`
						});
						matchPos = haystack.indexOf(needle, matchPos + Math.max(1, needle.length));
					}
				}
			} else if (epubInstance?.spine?.spineItems) {
				const spineItems = epubInstance.spine.spineItems as any[];
				for (const item of spineItems) {
					if (token !== searchToken) return;
					if (results.length >= 50) break;
					try {
						await item.load(epubInstance.load.bind(epubInstance));
						const found: Array<{ cfi: string; excerpt: string }> = item.find(query) || [];
						for (const match of found) {
							if (results.length >= 50) break;
							if (matchCase && !(match.excerpt || '').includes(query)) continue;
							results.push({
								mode: 'paginated',
								cfi: match.cfi,
								excerpt: (match.excerpt || '').replace(/\s+/g, ' ').trim()
							});
						}
					} catch {
						// Skip spine items that fail to parse during search.
					} finally {
						item.unload?.();
					}
				}
			}
			if (token !== searchToken) return;
			searchResults = results;
			currentSearchResult = results.length > 0 ? 1 : 0;
			if (results.length > 0) {
				goToSearchResult(0);
			}
		} catch (e) {
			console.warn('Search failed:', e);
		} finally {
			if (token === searchToken) {
				isSearching = false;
			}
		}
	}

	function prevSearchResult() {
		if (currentSearchResult > 1) {
			currentSearchResult--;
			goToSearchResult(currentSearchResult - 1);
		}
	}

	function nextSearchResult() {
		if (currentSearchResult < searchResults.length) {
			currentSearchResult++;
			goToSearchResult(currentSearchResult - 1);
		}
	}

	function goToSearchResult(index: number) {
		const result = searchResults[index];
		if (!result) return;
		currentSearchResult = index + 1;
		if (result.mode === 'continuous' && typeof result.blockIndex === 'number') {
			const blocks = continuousTextBlocks();
			const target = blocks[result.blockIndex];
			if (target) {
				highlightedSearchBlock?.classList.remove('search-result-highlight');
				target.classList.add('search-result-highlight');
				highlightedSearchBlock = target;
				target.scrollIntoView({ behavior: 'smooth', block: 'center' });
			}
		} else if (result.cfi && rendition) {
			void rendition.display(result.cfi);
		}
	}

	function setupScrollPreload() {
		detachScrollPreload();
		const container = document.getElementById('epub-container');
		if (!container) return;
		scrollPreloadHandler = () => {
			if (scrollPreloadTimeout) clearTimeout(scrollPreloadTimeout);
			scrollPreloadTimeout = setTimeout(() => {
				const threshold = 500;
				const scrollTop = container.scrollTop;
				const scrollHeight = container.scrollHeight;
				const clientHeight = container.clientHeight;
				if (scrollHeight - scrollTop - clientHeight < threshold) {
					void rendition?.next();
				}
			}, 100);
		};
		container.addEventListener('scroll', scrollPreloadHandler, { passive: true });
	}

	function bindRenditionEvents() {
		if (!rendition) return;
		rendition.hooks.content.register(hideBookScrollbars);
		rendition.on('keydown', handleKeydown);
		rendition.on('relocated', (location: any) => {
			currentLocation = location.start.href || '';
			const cfi = location.start.cfi || '';
			currentCfi = cfi;
			if (epubInstance && epubInstance.locations && cfi) {
				const percentage = epubInstance.locations.percentageFromCfi(cfi);
				if (percentage !== null && !isNaN(percentage)) {
					setCurrentProgress(percentage * 100);
				}
			}
			if (location.start.href) {
				const label = findTocChapterLabel(epubToc, location.start.href);
				if (label) currentChapter = label;
			}
			updateNavState();
			if (!isRestoringPaginatedProgress) {
				queueProgressSave(cfi);
			}
		});
		rendition.on('rendered', (_section: any, view: any) => {
			attachWheelNavigationTarget(view);
			if (!settings.originalLayout) {
				injectCssOverride();
			}
		});
	}

	async function reinitializeRendition() {
		if (!epubInstance) return;
		cleanupRenditionOnly();
		const isScrolled = settings.flow === 'scrolled';
		rendition = epubInstance.renderTo('epub-container', {
			width: '100%',
			height: '100%',
			manager: isScrolled ? 'continuous' : 'default',
			flow: isScrolled ? 'scrolled' : settings.flow,
			spread: settings.maxColumnCount > 1 ? 'auto' : 'none',
			minSpreadWidth: isScrolled ? 0 : 800,
			gap: isScrolled ? '20px' : '0'
		});
		bindRenditionEvents();
		updateTypographyOverrides();
		updateThemeOverrides();
		applyVisualFilters();
		isRestoringPaginatedProgress = true;
		try {
			await displaySavedPaginatedLocation();
		} finally {
			isRestoringPaginatedProgress = false;
		}
		injectCssOverride();
		updateNavState();
		if (isScrolled) {
			setupScrollPreload();
		}
		resetTopBarBehavior();
	}

	async function ensurePaginatedBookReady() {
		if (!browser || !book || epubInstance) return;

		let bookData = getCachedProcessedEpub(book.id, bookCacheFormat);
		if (!bookData) {
			const response = await fetch(withReaderFile(`/api/books/${book.id}/processed-file?format=${encodeURIComponent(bookFormat)}`, activeFile));
			if (!response.ok) {
				throw new Error(`Failed to fetch processed EPUB file: ${response.status}`);
			}
			bookData = await response.arrayBuffer();
			cacheProcessedEpub(book.id, bookData, bookCacheFormat);
		}

		epubInstance = ePub(bookData);
		await epubInstance.ready;
		await epubInstance.loaded.navigation;

		const cachedLocations = getCachedEpubLocations(book.id, bookCacheFormat);
		if (cachedLocations) {
			epubInstance.locations.load(cachedLocations);
		} else {
			await epubInstance.locations.generate(1200);
			cacheEpubLocations(book.id, epubInstance.locations.save(), bookCacheFormat);
		}

		epubToc = epubInstance.navigation?.toc || [];
	}

	async function initReader() {
		if (!browser || !book) return;

		try {
			await fetchProgress();
			if (paginatedPreloadPromise) {
				await paginatedPreloadPromise;
			}
			await ensurePaginatedBookReady();

			const isScrolled = settings.flow === 'scrolled';
			cleanupRenditionOnly();
			rendition = epubInstance.renderTo('epub-container', {
				width: '100%',
				height: '100%',
				manager: isScrolled ? 'continuous' : 'default',
				flow: isScrolled ? 'scrolled' : settings.flow,
				spread: settings.maxColumnCount > 1 ? 'auto' : 'none',
				minSpreadWidth: isScrolled ? 0 : 800,
				gap: isScrolled ? '20px' : '0'
			});
			bindRenditionEvents();

			updateTypographyOverrides();
			updateThemeOverrides();
			applyVisualFilters();

			isRestoringPaginatedProgress = true;
			try {
				await displaySavedPaginatedLocation();
			} finally {
				isRestoringPaginatedProgress = false;
			}
			injectCssOverride();
			updateNavState();

			if (isScrolled) {
				setupScrollPreload();
			}
			resetTopBarBehavior();

		} catch (e) {
			console.error('Failed to initialize reader:', e);
			error = `Failed to initialize reader: ${e instanceof Error ? e.message : String(e)}`;
			cleanup();
		}
	}

	async function fetchProgress() {
		if (progressController) {
			const mode: ReaderMode = bookFormat === 'epub' && !settings.continuousMode ? 'epub_paginated' : 'continuous_text';
			savedProgress = readingPositionAsLegacy(progressController.position, mode);
			if (typeof savedProgress?.percent === 'number') {
				setCurrentProgress(savedProgress.percent);
				lastSavedProgress = currentProgress;
			}
		}
	}

	function setCurrentProgress(percent: number) {
		if (!Number.isFinite(percent)) return;
		currentProgress = Number(Math.max(0, Math.min(100, percent)).toFixed(4));
	}

	function queueProgressSave(cfi?: string, immediate = false) {
		if (!book || !readerReady || isRestoringContinuousProgress || isRestoringPaginatedProgress) return;
		pendingProgressCfi = cfi || pendingProgressCfi;

		if (!immediate && lastSavedProgress !== null) {
			const delta = Math.abs(currentProgress - lastSavedProgress);
			if (delta < PROGRESS_SAVE_MIN_DELTA) {
				return;
			}
		}

		if (progressSaveTimer) {
			clearTimeout(progressSaveTimer);
			progressSaveTimer = null;
		}

		if (immediate) {
			void saveProgressNow(pendingProgressCfi);
			pendingProgressCfi = undefined;
			return;
		}

		progressSaveTimer = setTimeout(() => {
			progressSaveTimer = null;
			void saveProgressNow(pendingProgressCfi);
			pendingProgressCfi = undefined;
		}, PROGRESS_SAVE_DEBOUNCE_MS);
	}

	function flushProgressSave() {
		if (progressSaveTimer) {
			clearTimeout(progressSaveTimer);
			progressSaveTimer = null;
		}

		if (!book || !readerReady || isRestoringContinuousProgress || isRestoringPaginatedProgress) return;
		void saveProgressNow(pendingProgressCfi);
		pendingProgressCfi = undefined;
	}

	async function saveProgressNow(cfi?: string, _timeoutMs = 3500) {
		if (!book || !progressController || error || !readerReady || isRestoringContinuousProgress || isRestoringPaginatedProgress) return;
		const percent = currentProgress;
		const paginated = bookFormat === 'epub' && !settings.continuousMode;
		const mode: ReaderMode = paginated ? 'epub_paginated' : 'continuous_text';
		const resolvedCfi = cfi || currentCfi;
		const locator = paginated && resolvedCfi
			? { type: 'epub_cfi', cfi: resolvedCfi }
			: captureContinuousTextAnchor();
		const reachedEnd = paginated
			? !canNext && percent >= 99.999
			: !!continuousScrollEl && continuousScrollEl.scrollTop + continuousScrollEl.clientHeight >= continuousScrollEl.scrollHeight - 2;
		await progressController.checkpoint({ readerMode: mode, percent, locator, reachedEnd });
		lastSavedProgress = percent;
		savedProgress = readingPositionAsLegacy(progressController.position, mode);
	}

	function continuousTextBlocks(): HTMLElement[] {
		if (!continuousScrollEl) return [];
		return Array.from(continuousScrollEl.querySelectorAll<HTMLElement>('h1, h2, h3, h4, h5, h6, p, li, blockquote, pre'));
	}

	function captureContinuousTextAnchor(): Record<string, unknown> {
		if (!continuousScrollEl) return { type: 'text_percent' };
		const containerTop = continuousScrollEl.getBoundingClientRect().top;
		const blocks = continuousTextBlocks();
		const index = blocks.findIndex((block) => block.getBoundingClientRect().bottom > containerTop + 12);
		const blockIndex = index >= 0 ? index : Math.max(0, blocks.length - 1);
		const exact = (blocks[blockIndex]?.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 280);
		return exact
			? { type: 'text_quote', exact, block_index: blockIndex }
			: { type: 'text_percent' };
	}

	async function loadContinuousContent() {
		if (!book) return;
		continuousLoading = true;
		try {
			const res = await fetch(withReaderFile(`/api/books/${book.id}/continuous?format=${encodeURIComponent(bookFormat)}`, activeFile));
			if (res.ok) {
				const content = await res.text();
				if (!content.trim()) {
					error = 'The converted reader content was empty.';
					return;
				}
				continuousContent = content;
				cacheBook(book.id, continuousContent, bookCacheFormat);
				loadContinuousToc();
			} else {
				error = await responseErrorMessage(res, 'Failed to load continuous content.');
			}
			await tick();
			if (continuousContent) {
				applyContinuousContentStyles();
				await restoreContinuousProgress();
			}
		} catch (e) {
			console.error('Failed to load continuous content:', e);
			error = 'Failed to load continuous content.';
		} finally {
			continuousLoading = false;
		}
	}

	async function restoreContinuousProgress() {
		if (!savedProgress?.percent) {
			setCurrentProgress(0);
			return;
		}

		const savedPercent = Math.max(0, Math.min(100, savedProgress.percent));
		setCurrentProgress(savedPercent);
		if (!continuousScrollEl) return;

		clearContinuousRestoreTimers();

		const applySavedScrollPosition = () => {
			if (!continuousScrollEl) return;

			const maxScroll = continuousScrollEl.scrollHeight - continuousScrollEl.clientHeight;
			if (maxScroll <= 0) return;

			isRestoringContinuousProgress = true;
			continuousRestoreSuppressUntil = performance.now() + 250;
			const anchor = savedProgress?.text_anchor;
			const blocks = continuousTextBlocks();
			let anchored = false;
			if (anchor?.exact && blocks.length > 0) {
				const preferred = Number.isInteger(anchor.block_index) ? blocks[anchor.block_index] : null;
				const target = preferred?.textContent?.replace(/\s+/g, ' ').trim().includes(anchor.exact)
					? preferred
					: blocks.find((block) => block.textContent?.replace(/\s+/g, ' ').trim().includes(anchor.exact));
				if (target) {
					const containerTop = continuousScrollEl.getBoundingClientRect().top;
					continuousScrollEl.scrollTop += target.getBoundingClientRect().top - containerTop;
					anchored = true;
				}
			}
			if (!anchored) {
				continuousScrollEl.scrollTop = (savedPercent / 100) * maxScroll;
			}

			requestAnimationFrame(() => {
				lastContinuousScrollTop = continuousScrollEl?.scrollTop ?? 0;
				isRestoringContinuousProgress = false;
			});
		};

		try {
			await tick();

			for (let attempt = 0; attempt < 8; attempt++) {
				if (!continuousScrollEl) {
					return;
				}

				await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)));
				applySavedScrollPosition();
			}

			continuousRestoreTimers = [250, 750, 1500, 3000].map((delay) =>
				setTimeout(applySavedScrollPosition, delay)
			);
		} finally {
			setTimeout(() => {
				lastContinuousScrollTop = continuousScrollEl?.scrollTop ?? 0;
				isRestoringContinuousProgress = false;
			}, 150);
		}
	}

	function getResumeCfi(): string | null {
		if (
			epubInstance?.locations &&
			typeof savedProgress?.percent === 'number' &&
			savedProgress.percent > 0
		) {
			return epubInstance.locations.cfiFromPercentage(
				Math.max(0, Math.min(1, savedProgress.percent / 100))
			);
		}

		return null;
	}

	async function displaySavedPaginatedLocation() {
		if (!rendition) return;

		const savedPercent = typeof savedProgress?.percent === 'number'
			? Math.max(0, Math.min(100, savedProgress.percent))
			: null;

		if (savedPercent !== null) {
			setCurrentProgress(savedPercent);
		}

		if (savedProgress?.cfi) {
			try {
				await rendition.display(savedProgress.cfi);
				return;
			} catch (error) {
				console.warn('Saved EPUB CFI could not be restored; falling back to saved percent:', error);
			}
		}

		const percentCfi = getResumeCfi();
		if (percentCfi) {
			try {
				await rendition.display(percentCfi);
				return;
			} catch (error) {
				console.warn('Saved EPUB percent could not be restored:', error);
			}
		}

		await rendition.display();
	}

	async function loadContinuousToc() {
		if (!book) return;
		try {
			const res = await fetch(withReaderFile(`/api/books/${book.id}/continuous/toc?format=${encodeURIComponent(bookFormat)}`, activeFile));
			if (res.ok) {
				continuousToc = await res.json();
			}
		} catch (e) {
			console.error('Failed to load TOC:', e);
		}
	}

	function handleContinuousScroll() {
		if (!continuousScrollEl) return;
		if (isRestoringContinuousProgress || performance.now() < continuousRestoreSuppressUntil) {
			lastContinuousScrollTop = continuousScrollEl.scrollTop;
			return;
		}
		clearContinuousRestoreTimers();
		const { scrollTop, scrollHeight, clientHeight } = continuousScrollEl;
		const maxScroll = scrollHeight - clientHeight;
		if (maxScroll > 0) {
			setCurrentProgress((scrollTop / maxScroll) * 100);
			queueProgressSave();
		}

		if (performance.now() < preserveChromeAfterSeekUntil) {
			showTopBar(false);
			lastContinuousScrollTop = scrollTop;
			return;
		}

		if (!settings.autoHideControls || controlsNeedToStayVisible()) {
			lastContinuousScrollTop = scrollTop;
			return;
		}

		const delta = scrollTop - lastContinuousScrollTop;
		if (delta > TOP_BAR_SCROLL_DELTA) {
			hideTopBar();
		}

		lastContinuousScrollTop = scrollTop;
	}

	function resetToDefaults() {
		readerSettings.resetToDefaults('epub');
	}

	onMount(() => {
		const handleReaderVisibilityChange = () => {
			if (document.visibilityState === 'hidden') {
				resetInterruptedGestureState();
				flushProgressSave();
			}
		};
		const handlePageExit = () => {
			resetInterruptedGestureState();
			if (closeTasksStarted) return;
			flushProgressSave();
			void endSession(true);
		};
		const handleResize = () => {
			if (viewportResizeTimeout) {
				clearTimeout(viewportResizeTimeout);
			}
			viewportResizeTimeout = setTimeout(() => {
				if (settings.continuousMode && continuousContent) {
					applyContinuousContentStyles();
					return;
				}
				if (rendition) {
					void reinitializeRendition();
				}
			}, 150);
		};

		window.addEventListener('pagehide', handlePageExit);
		window.addEventListener('beforeunload', handlePageExit);
		window.addEventListener('blur', resetInterruptedGestureState);
		window.addEventListener('wheel', handleWheelNavigation, { passive: false });
		window.addEventListener('resize', handleResize);
		window.addEventListener('keydown', handleKeydown);
		document.addEventListener('visibilitychange', handleReaderVisibilityChange);

		return () => {
			window.removeEventListener('pagehide', handlePageExit);
			window.removeEventListener('beforeunload', handlePageExit);
			window.removeEventListener('blur', resetInterruptedGestureState);
			window.removeEventListener('wheel', handleWheelNavigation);
			window.removeEventListener('resize', handleResize);
			window.removeEventListener('keydown', handleKeydown);
			document.removeEventListener('visibilitychange', handleReaderVisibilityChange);
			if (viewportResizeTimeout) {
				clearTimeout(viewportResizeTimeout);
			}
			cleanup();
		};
	});

	$effect(() => {
		if (readerReady || initialProcessing || error) return;
		if (bookLoaded && book && !loading && !error) {
			tick().then(async () => {
				initialProcessing = true;
				processingMessage = 'Loading book content...';
				try {
					await fetchProgress();

					// Continuous mode uses the converted HTML reader and restores by percent.
					// Paginated EPUB mode uses epub.js and restores by CFI.
					if (bookFormat !== 'epub' || settings.continuousMode) {
						settings = { ...settings, continuousMode: true };
						await preloadBookContent();
					} else {
						await initReader();
					}

					if (settings.continuousMode && continuousContent) {
						await tick();
						applyContinuousContentStyles();
						await restoreContinuousProgress();
					}

					if (!error) {
						readerReady = true;
					}
				} finally {
					initialProcessing = false;
				}
			});
		}
	});
</script>

<svelte:head>
	<title>{readerTitle === 'Loading...' ? 'Reading' : readerTitle} - Cryptorum</title>
	<link rel="stylesheet" href="/fonts/spectral.css" />
</svelte:head>

<div
	class="epub-reader"
	style="background-color: {getReaderTheme(settings.theme).background};"
	role="presentation"
	onpointerdown={handleReaderPointerDown}
	onpointermove={handleReaderPointerMove}
	onpointerup={handleReaderPointerUp}
	onpointercancel={handleReaderPointerCancel}
>
	{#if !readerReady && !error}
		<div class="initial-loading-overlay">
			<div class="initial-loading-content">
				<div class="initial-loading-logo">
					<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
						<path d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253"></path>
					</svg>
				</div>
				<p class="initial-loading-title">{readerTitle}</p>
				<div class="initial-loading-spinner"></div>
				<p class="initial-loading-message">
					{loading || !book ? 'Loading book details...' : processingMessage}
				</p>
			</div>
		</div>
	{/if}
	{#if error}
		<div class="initial-loading-overlay" aria-live="polite">
			<div class="initial-loading-content">
				<p class="error-text">{error}</p>
				<button type="button" class="btn" onclick={() => window.location.reload()}>Try again</button>
				<a href={getReaderReturnUrl()} class="btn">Back to book</a>
			</div>
		</div>
	{/if}

	<!-- Top Navigation Bar -->
	<header class="top-nav" class:top-nav-hidden={!topBarVisible}>
		<div class="nav-left">
			<a
				href={getReaderReturnUrl()}
				class="nav-btn nav-close"
				title="Close (Esc)"
				aria-label="Close reader"
				onclick={closeReader}
			>
				<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
					<line x1="18" y1="6" x2="6" y2="18"></line>
					<line x1="6" y1="6" x2="18" y2="18"></line>
				</svg>
			</a>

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
				currentPage={Math.round(progress)}
				totalPages={100}
				labelOverride={`${Math.max(0, Math.min(100, Math.round(progress)))}%`}
				disabled={!readerReady}
				canPrev={canStepPrev}
				canNext={canStepNext}
				onPrev={() => void goPrev()}
				onNext={() => void goNext()}
			/>
		</div>

		<div class="nav-center">
			<span class="book-title" title={readerTitle}>{readerTitle}</span>
			{#if showCurrentSection && currentChapter}
				<span class="chapter-title" title={currentChapter}>{currentChapter}</span>
			{/if}
		</div>

		<div class="nav-right">
			<ReaderClock />

			<button
				type="button"
				onclick={toggleRightSidebar}
				class="nav-btn"
				class:active={rightSidebarOpen}
				aria-expanded={rightSidebarOpen}
				title="Settings"
				aria-label="Reader settings"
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
			bind:element={progressBarEl}
			progress={progress}
			visible={topBarVisible}
			variant="top"
			interactive={true}
			showThumb={true}
			ariaLabel="Reading progress"
			ariaValueMin={0}
			ariaValueMax={100}
			ariaValueNow={Math.max(0, Math.min(100, Math.round(progress)))}
			previewLabel={progressPreviewLabel}
			previewDetail={currentChapter}
			previewProgress={progressPreviewPercent}
			onpointerdown={(e) => handleProgressPointerDown(e)}
			onpointerenter={(e) => handleProgressPointerEnter(e)}
			onpointerleave={() => clearProgressPreview()}
			onpointermove={(e) => handleProgressPointerMove(e)}
			onpointerup={(e) => handleProgressPointerUp(e)}
			onpointercancel={(e) => handleProgressPointerCancel(e)}
			onkeydown={handleProgressBarKeydown}
		/>
	</header>

	{#if readerReady && !error}
		<ReaderBookmarkRibbon
			bookmarked={isBookmarked}
			hidden={leftSidebarOpen}
			topBarVisible={topBarVisible}
			disabled={bookmarkSaving}
			onclick={() => void toggleBookmark()}
		/>
	{/if}

	<!-- Main Content Area -->
	<div class="main-content">
		<!-- Left Sidebar -->
		<aside class="left-sidebar" class:open={leftSidebarOpen}>
			<ReaderTabs tabs={readerNavigationTabs} value={activeSidebarTab} idPrefix="epub-navigation" label="EPUB navigation tabs" onchange={(value) => activeSidebarTab = value} />

			<div class="sidebar-content" id={`epub-navigation-panel-${activeSidebarTab}`} role="tabpanel" aria-labelledby={`epub-navigation-tab-${activeSidebarTab}`} tabindex="0">
				{#if activeSidebarTab === 'toc'}
					<div class="toc-panel">
						{#snippet tocItems(items: any[], depth: number)}
							{#each items as item}
								<li class="outline-item" style="padding-left: {depth * 12}px">
									<button onclick={() => goToTocItem(item)} class="outline-btn" title={item.label || item.href}>
										{item.label || item.href || 'Untitled'}
									</button>
									{#if item.children && item.children.length > 0}
										<ul class="outline-list">
											{@render tocItems(item.children, depth + 1)}
										</ul>
									{/if}
									{#if item.subitems && item.subitems.length > 0}
										<ul class="outline-list">
											{@render tocItems(item.subitems, depth + 1)}
										</ul>
									{/if}
								</li>
							{/each}
						{/snippet}

						{#if settings.continuousMode}
							{#if continuousToc.length > 0}
								<ul class="outline-list">
									{@render tocItems(continuousToc, 0)}
								</ul>
							{:else}
								<p class="empty-message">No table of contents</p>
							{/if}
						{:else}
							{#if epubToc.length > 0}
								<ul class="outline-list">
									{@render tocItems(epubToc, 0)}
								</ul>
							{:else}
								<p class="empty-message">No table of contents</p>
							{/if}
						{/if}
					</div>
				{:else if activeSidebarTab === 'bookmarks'}
					<div class="bookmarks-panel">
						<button
							class="bookmark-panel-button"
							class:active={isBookmarked}
							disabled={bookmarkSaving}
							onclick={() => void toggleBookmark()}
						>
							<svg class="icon-sm" viewBox="0 0 24 24" fill={isBookmarked ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2">
								<path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"></path>
							</svg>
							<span>{isBookmarked ? 'Remove current bookmark' : 'Bookmark current location'}</span>
						</button>
						{#if bookmarks.length > 0}
							<ul class="bookmark-list">
								{#each bookmarks as bm (bm.id)}
									<li class="bookmark-item">
										<button type="button" class="bookmark-jump-btn" onclick={() => jumpToBookmark(bm)}>
											<span class="bookmark-label">{bm.label || bm.cfi}</span>
										</button>
										<button type="button" class="bookmark-delete-btn" aria-label="Delete bookmark" onclick={() => void deleteBookmarkById(bm.id)}>×</button>
									</li>
								{/each}
							</ul>
						{:else}
							<p class="empty-message">No bookmarks yet</p>
						{/if}
					</div>
				{:else if activeSidebarTab === 'search'}
					<div class="search-panel">
						<div class="search-input-wrap">
							<input
								type="text"
								bind:value={searchQuery}
								onkeydown={(e) => e.key === 'Enter' && void performSearch()}
								placeholder="Search..."
								class="search-input"
							/>
							<div class="search-count">
								{#if searchResults.length > 0}
									<span>{currentSearchResult}</span>
									<span class="sep">/</span>
									<span>{searchResults.length}</span>
								{/if}
							</div>
						</div>
						<div class="search-nav">
							<label class="search-case-toggle">
								<input type="checkbox" bind:checked={matchCase} onchange={() => { if (searchQuery.trim()) void performSearch(); }} />
								<span>Match case</span>
							</label>
							<button onclick={() => void performSearch()} class="nav-btn-sm" aria-label="Run search" title="Search">Go</button>
							<button onclick={prevSearchResult} class="nav-btn-sm" disabled={currentSearchResult <= 1} aria-label="Previous search result">
								<svg class="icon-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<polyline points="18 15 12 9 6 15"></polyline>
								</svg>
							</button>
							<button onclick={nextSearchResult} class="nav-btn-sm" disabled={currentSearchResult >= searchResults.length} aria-label="Next search result">
								<svg class="icon-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
									<polyline points="6 9 12 15 18 9"></polyline>
								</svg>
							</button>
						</div>
						{#if isSearching}
							<p class="search-status">Searching...</p>
						{:else if searchResults.length === 0 && searchQuery.trim()}
							<p class="search-status">No results found</p>
						{:else if searchResults.length > 0}
							<ul class="search-results-list">
								{#each searchResults as result, idx}
									<li>
										<button
											type="button"
											class="search-result-btn"
											class:active={currentSearchResult === idx + 1}
											onclick={() => goToSearchResult(idx)}
										>
											{result.excerpt}
										</button>
									</li>
								{/each}
							</ul>
						{/if}
					</div>
				{/if}
			</div>
		</aside>

		<!-- Click outside to close open sidebars -->
		{#if leftSidebarOpen || rightSidebarOpen}
			<button
				type="button"
				class="sidebar-close-overlay"
				onclick={() => { leftSidebarOpen = false; rightSidebarOpen = false; }}
				aria-label="Close sidebar"
			></button>
		{/if}

		<!-- EPUB Container - Both modes rendered, show/hide based on mode -->
		<div
			id="continuous-container"
			class="continuous-container"
			class:hidden-mode={!settings.continuousMode}
		>
			<div class="continuous-content" bind:this={continuousScrollEl} onscroll={handleContinuousScroll}>
				{#if continuousContent}
					{@html continuousContent}
				{:else if continuousLoading || initialProcessing}
					<div class="loading-state" aria-live="polite">
						<div class="loading-spinner"></div>
						<p>Loading reader content...</p>
					</div>
				{:else if error}
					<p class="error-text">{error}</p>
				{:else}
					<p class="error-text">No content loaded. Please try refreshing.</p>
				{/if}
			</div>
		</div>

		<div id="epub-container" class="epub-container" class:hidden-mode={settings.continuousMode}>
			{#if loading}
				<div class="loading-state" aria-live="polite">
					<div class="loading-spinner"></div>
					<p>Loading EPUB...</p>
				</div>
			{:else if error}
				<div class="error-message">
					<p>{error}</p>
					<button type="button" class="btn" onclick={() => window.location.reload()}>Try again</button>
				<a href={getReaderReturnUrl()} class="btn">Back to book</a>
				</div>
			{:else}
				<!-- Tap zones for navigation in paged mode -->
				{#if settings.flow === 'paginated'}
					<button
						class="tap-zone tap-prev"
						onclick={goPrev}
						disabled={!canPrev}
						aria-label="Previous page"
					></button>
					{#if topBarVisible === false && settings.autoHideControls}
						<button
							class="center-reveal-zone"
							onclick={resetTopBarBehavior}
							aria-label="Show controls"
						></button>
					{/if}
					<button
						class="tap-zone tap-next"
						onclick={goNext}
						disabled={!canNext}
						aria-label="Next page"
					></button>
					<button
						class="floating-nav floating-prev"
						onclick={goPrev}
						aria-label="Previous page"
						disabled={!canPrev}
					>
						<svg class="icon-lg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<polyline points="15 18 9 12 15 6"></polyline>
						</svg>
					</button>
					<button
						class="floating-nav floating-next"
						onclick={goNext}
						aria-label="Next page"
						disabled={!canNext}
					>
						<svg class="icon-lg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
							<polyline points="9 18 15 12 9 6"></polyline>
						</svg>
					</button>
				{/if}
			{/if}
		</div>

		<!-- Right Sidebar - Settings -->
		<aside class="right-sidebar" class:open={rightSidebarOpen}>
			<ReaderTabs tabs={readerSettingsTabs} value={activeSettingsTab} idPrefix="epub" label="EPUB settings tabs" onchange={(value) => activeSettingsTab = value} />

			<div class="settings-content" id={`epub-panel-${activeSettingsTab}`} role="tabpanel" aria-labelledby={`epub-tab-${activeSettingsTab}`} tabindex="0">
				{#if activeSettingsTab === 'typography'}
					<div class="settings-section">
						<div class="settings-label">Font Family</div>
						<div class="grid grid-cols-2 gap-2">
							{#each fontFamilies as font}
								<button
									onclick={() => updateSetting('fontFamily', font.id)}
									class="font-btn"
									class:active={settings.fontFamily === font.id}
									style="font-family: {font.family};"
								>
									{font.name}
								</button>
							{/each}
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Font Size: {settings.fontSize}px</div>
						<div class="range-row">
							<button onclick={() => updateSetting('fontSize', Math.max(10, settings.fontSize - 1))} class="range-btn">−</button>
							<input
								type="range"
								min="10"
								max="32"
								value={settings.fontSize}
								oninput={(e) => updateSetting('fontSize', parseInt(e.currentTarget.value))}
								class="range-input"
							/>
							<button onclick={() => updateSetting('fontSize', Math.min(32, settings.fontSize + 1))} class="range-btn">+</button>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Font Weight</div>
						<div class="grid grid-cols-2 gap-2">
							{#each fontWeightOptions as option}
								<button
									onclick={() => updateSetting('fontWeight', option.value)}
									class="font-btn"
									class:active={settings.fontWeight === option.value}
								>
									{option.label}
								</button>
							{/each}
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Line Height: {settings.lineHeight.toFixed(1)}</div>
						<div class="range-row">
							<button onclick={() => updateSetting('lineHeight', Math.max(1.0, settings.lineHeight - 0.1))} class="range-btn">−</button>
							<input
								type="range"
								min="1.0"
								max="2.2"
								step="0.1"
								value={settings.lineHeight}
								oninput={(e) => updateSetting('lineHeight', parseFloat(e.currentTarget.value))}
								class="range-input"
							/>
							<button onclick={() => updateSetting('lineHeight', Math.min(2.2, settings.lineHeight + 0.1))} class="range-btn">+</button>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Text Alignment</div>
						<div class="button-group">
							<button
								onclick={() => updateSetting('justify', false)}
								class="option-btn"
								class:active={settings.justify === false}
							>
								Left
							</button>
							<button
								onclick={() => updateSetting('justify', true)}
								class="option-btn"
								class:active={settings.justify === true}
							>
								Justified
							</button>
						</div>
					</div>

				{:else if activeSettingsTab === 'display'}
					<div class="settings-section">
						<div class="settings-label">Theme</div>
						<div class="theme-grid">
							{#each epubThemes as theme}
								<button
									onclick={() => updateSetting('theme', theme.id)}
									class="theme-btn"
									class:active={settings.theme === theme.id}
								>
									<ThemePreviewSwatch background={theme.bg} foreground={theme.text} sizeClass="h-8 w-8" />
									<span>{theme.name}</span>
								</button>
							{/each}
							{#if appTheme?.appearance.customThemes?.length}
								{#each appTheme.appearance.customThemes as customTheme}
									<div class="theme-custom-wrap">
										<button
											onclick={() => updateSetting('theme', customTheme.id)}
											class="theme-btn"
											class:active={settings.theme === customTheme.id}
										>
											<ThemePreviewSwatch background={customTheme.background} foreground={customTheme.foreground} sizeClass="h-8 w-8" />
											<span>{customTheme.name}</span>
										</button>
										<button class="theme-delete-btn" onclick={() => deleteReaderTheme(customTheme.id, customTheme.name)} aria-label="Remove {customTheme.name}">
											×
										</button>
									</div>
								{/each}
							{/if}
							<button class="theme-btn theme-add-btn" onclick={addReaderTheme}>
								<span class="theme-add-icon">+</span>
								<span>Add Theme</span>
							</button>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Max Width</div>
						<div class="max-width-control">
							<button
								onclick={() => updateSetting('continuousMaxWidth', Math.max(200, settings.continuousMaxWidth - 40))}
								class="max-width-btn"
							>
								−
							</button>
							<input
								type="text"
								value={settings.continuousMaxWidth}
								onchange={(e) => {
									const val = parseInt(e.currentTarget.value);
									if (!isNaN(val) && val >= 200 && val <= 1600) {
										updateSetting('continuousMaxWidth', val);
									} else {
										e.currentTarget.value = settings.continuousMaxWidth.toString();
									}
								}}
								class="max-width-input"
							/>
							<button
								onclick={() => updateSetting('continuousMaxWidth', Math.min(1600, settings.continuousMaxWidth + 40))}
								class="max-width-btn"
							>
								+
							</button>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Brightness: {settings.brightness}%</div>
						<input
							type="range"
							min="50"
							max="150"
							value={settings.brightness}
							oninput={(e) => updateSetting('brightness', parseInt(e.currentTarget.value))}
							class="range-input-full"
						/>
					</div>

					{#if bookFormat === 'epub'}
					<div class="settings-section">
						<div class="settings-label">Reading Mode</div>
						<div class="button-group">
							<button
								onclick={() => { updateSetting('continuousMode', false); updateSetting('flow', 'paginated'); }}
								class="option-btn"
								class:active={!settings.continuousMode}
							>
								Paged
							</button>
							<button
								onclick={() => { updateSetting('continuousMode', true); updateSetting('flow', 'scrolled'); }}
								class="option-btn"
								class:active={settings.continuousMode}
							>
								Scrolled
							</button>
						</div>
					</div>
					{/if}

					<div class="settings-section">
						<div class="settings-label">Images</div>
						<div class="button-group">
							<button
								onclick={() => updateSetting('showImages', true)}
								class="option-btn"
								class:active={settings.showImages !== false}
							>
								Show
							</button>
							<button
								onclick={() => updateSetting('showImages', false)}
								class="option-btn"
								class:active={settings.showImages === false}
							>
								Hide
							</button>
						</div>
					</div>

					{#if settings.showImages !== false}
						<div class="settings-section">
							<div class="settings-label">Image Size</div>
							<div class="button-group">
								<button
									onclick={() => updateSetting('imageSize', 'fit-width')}
									class="option-btn"
									class:active={settings.imageSize === 'fit-width' || !settings.imageSize}
								>
									Width
								</button>
								<button
									onclick={() => updateSetting('imageSize', 'fit-page')}
									class="option-btn"
									class:active={settings.imageSize === 'fit-page'}
								>
									Page
								</button>
								<button
									onclick={() => updateSetting('imageSize', 'actual-size')}
									class="option-btn"
									class:active={settings.imageSize === 'actual-size'}
								>
									Actual
								</button>
							</div>
						</div>

						<div class="settings-section">
							<div class="settings-label">Image Filter</div>
							<div class="button-group">
								<button
									onclick={() => updateSetting('imageGrayscale', false)}
									class="option-btn"
									class:active={!settings.imageGrayscale}
								>
									Color
								</button>
								<button
									onclick={() => updateSetting('imageGrayscale', true)}
									class="option-btn"
									class:active={settings.imageGrayscale}
								>
									Grayscale
								</button>
							</div>
						</div>
					{/if}

					<div class="settings-section">
						<div class="settings-label">Controls &amp; Display</div>
						<div class="switch-stack">
							<ReaderSwitch label="Auto-hide controls" checked={settings.autoHideControls} onchange={(value) => updateSetting('autoHideControls', value)} />
							<ReaderSwitch label="Show clock" checked={showReaderClock} onchange={updateShowClock} />
							<ReaderSwitch label="Show current section" checked={showCurrentSection} onchange={(value) => readerSettings.update((s) => ({ ...s, showCurrentSection: value }))} />
							<ReaderSwitch label="Use browser fullscreen" checked={settings.useStandardFullscreen} onchange={(value) => updateSetting('useStandardFullscreen', value)} />
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-label">Layout</div>
						<div class="button-group">
							<button
								onclick={() => updateSetting('originalLayout', false)}
								class="option-btn"
								class:active={!settings.originalLayout}
							>
								Custom
							</button>
							<button
								onclick={() => updateSetting('originalLayout', true)}
								class="option-btn"
								class:active={settings.originalLayout}
							>
								Original
							</button>
						</div>
					</div>

					<div class="settings-section">
						<button type="button" class="settings-action" onclick={resetToDefaults}>Reset defaults</button>
					</div>
				{/if}
			</div>
			</aside>
		</div>
	</div>

<style>
	:global(#epub-container .epub-container) { scrollbar-width: none; }
	:global(#epub-container .epub-container::-webkit-scrollbar) { display: none; }
	:global(.continuous-content .search-result-highlight) {
		outline: 2px solid var(--color-primary-500, #10b981);
		outline-offset: 4px;
		border-radius: 4px;
	}
	.bookmark-list,
	.search-results-list {
		list-style: none;
		margin: 12px 0 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.bookmark-item {
		display: flex;
		align-items: center;
		gap: 6px;
		border-radius: 8px;
		border: 1px solid var(--color-surface-border, rgba(148, 163, 184, 0.2));
		padding: 4px 6px;
	}
	.bookmark-jump-btn,
	.search-result-btn {
		flex: 1;
		min-width: 0;
		text-align: left;
		background: transparent;
		border: none;
		color: inherit;
		font-size: 13px;
		line-height: 1.4;
		cursor: pointer;
		padding: 6px 8px;
		border-radius: 6px;
	}
	.search-result-btn {
		width: 100%;
		border: 1px solid var(--color-surface-border, rgba(148, 163, 184, 0.2));
	}
	.search-result-btn.active,
	.bookmark-jump-btn:hover,
	.search-result-btn:hover {
		background: color-mix(in srgb, var(--color-primary-500, #10b981) 16%, transparent);
	}
	.bookmark-label {
		display: block;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.bookmark-delete-btn {
		flex: none;
		background: transparent;
		border: none;
		color: var(--color-surface-text-muted, #94a3b8);
		cursor: pointer;
		font-size: 16px;
		padding: 2px 6px;
		border-radius: 4px;
	}
	.bookmark-delete-btn:hover {
		color: #f87171;
	}
	.search-case-toggle {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		margin-right: auto;
		cursor: pointer;
		color: var(--color-surface-text-muted, #94a3b8);
	}
	.epub-reader {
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
		transform: translateY(0);
		transition: transform 0.22s ease, opacity 0.22s ease;
		will-change: transform, opacity;
	}

	.top-nav-hidden {
		transform: translateY(-100%);
		opacity: 0;
		pointer-events: none;
	}

	.nav-left,
	.nav-right {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}

	.nav-center {
		display: flex;
		justify-content: center;
		flex-direction: column;
		align-items: center;
		gap: 1px;
		min-width: 0;
		overflow: hidden;
		padding: 0 6px;
		text-align: center;
	}

	.nav-btn,
	.nav-close {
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
		text-decoration: none;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.nav-btn:hover:not(:disabled),
	.nav-close:hover {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.nav-btn:focus-visible,
	.nav-close:focus-visible {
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
		line-height: 1.2;
		max-width: 100%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.chapter-title {
		color: var(--color-surface-text-muted, #94a3b8);
		opacity: 0.78;
		font-size: 11px;
		line-height: 1.2;
		max-width: 100%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.icon { width: 19px; height: 19px; }
	.icon-sm { width: 16px; height: 16px; }
	.icon-xs { width: 12px; height: 12px; }

	.main-content {
		flex: 1;
		display: flex;
		overflow: hidden;
		position: relative;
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

	.sidebar-content:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: -3px; }

	.sidebar-content { flex: 1; overflow-y: auto; }

	.toc-panel,
	.bookmarks-panel,
	.search-panel { padding: 12px; }

	.outline-list { list-style: none; padding: 0; margin: 0; }
	.outline-item { margin-bottom: 4px; }

	.outline-btn {
		width: 100%;
		text-align: left;
		padding: 8px 12px;
		border: none;
		border-radius: 4px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		cursor: pointer;
		transition: background-color 0.15s;
	}

	.outline-btn:hover { background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85)); }

	.empty-message {
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 13px;
		text-align: center;
		padding: 20px;
	}

	.bookmark-panel-button {
		width: 100%;
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 10px 12px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		text-align: left;
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.bookmark-panel-button:hover,
	.bookmark-panel-button.active {
		border-color: var(--color-primary-500, #22c55e);
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-primary-500, #22c55e);
	}

	.search-input-wrap {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-bottom: 8px;
	}

	.search-input {
		flex: 1;
		padding: 8px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 4px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
	}

	.search-input:focus { outline: none; border-color: var(--color-primary-500, #22c55e); }

	.search-count { font-size: 12px; color: var(--color-surface-text-muted, #94a3b8); }
	.search-count .sep { margin: 0 2px; }

	.search-nav { display: flex; gap: 4px; }

	.nav-btn-sm {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border: none;
		border-radius: 4px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		cursor: pointer;
	}

	.nav-btn-sm:hover:not(:disabled) { background: var(--color-primary-500, #22c55e); }
	.nav-btn-sm:disabled { opacity: 0.3; cursor: not-allowed; }

	.search-status { font-size: 12px; color: var(--color-surface-text-muted, #94a3b8); text-align: center; margin-top: 8px; }

	.continuous-container {
		flex: 1;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		position: relative;
		min-height: 0;
		height: 100%;
	}

	.continuous-content {
		flex: 1;
		overflow-y: scroll;
		overflow-x: hidden;
		scrollbar-width: none;
		-ms-overflow-style: none;
		width: 100%;
		height: 100%;
		box-sizing: border-box;
	}

	.continuous-content::-webkit-scrollbar {
		display: none;
	}

	.continuous-content :global(body) {
		margin: 0;
		padding: 0;
		color: inherit;
		overflow-x: hidden;
		word-break: break-word;
		overflow-wrap: anywhere;
	}

	.continuous-content :global(p) {
		margin-bottom: 1em;
		color: inherit;
	}

	.continuous-content :global(br) {
		display: block;
		content: "";
		margin: 0.5em 0;
	}

	.continuous-content :global(img) {
		max-width: 100%;
		height: auto;
	}

	.continuous-content :global(video),
	.continuous-content :global(iframe),
	.continuous-content :global(svg) {
		max-width: 100%;
	}

	.continuous-content :global(pre) {
		max-width: 100%;
		overflow-x: auto;
	}

	.continuous-content :global(code) {
		word-break: break-word;
	}

	.continuous-content :global(table) {
		display: block;
		max-width: 100%;
		overflow-x: auto;
		-webkit-overflow-scrolling: touch;
	}

	.error-text {
		color: #ef4444;
		text-align: center;
		padding: 20px;
	}

	.epub-container {
		flex: 1;
		display: flex;
		align-items: center;
		justify-content: center;
		overflow: auto;
		position: relative;
		min-width: 0;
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

	.hidden-mode {
		display: none !important;
	}

	.loading-spinner {
		width: 48px;
		height: 48px;
		border: 3px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-top-color: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		animation: spin 1s linear infinite;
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

	.tap-zone {
		position: absolute;
		top: 0;
		bottom: 0;
		width: 25%;
		z-index: 5;
		background: transparent;
		border: none;
		cursor: pointer;
	}

	.tap-prev { left: 0; cursor: w-resize; }
	.tap-next { right: 0; cursor: e-resize; }

	.center-reveal-zone {
		position: absolute;
		top: 0;
		bottom: 0;
		left: 25%;
		width: 50%;
		z-index: 6;
		background: transparent;
		border: none;
		cursor: pointer;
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
		border-left: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		box-shadow: -12px 0 40px rgb(0 0 0 / 0.28);
		transform: translateX(100%);
		transition: transform 0.24s ease-in-out;
		z-index: 120;
	}

	.right-sidebar.open { transform: translateX(0); }

	.settings-content:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: -3px; }

	.settings-content {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		padding: 16px 16px calc(24px + env(safe-area-inset-bottom));
		scroll-padding-block: 16px;
	}

	.settings-section {
		margin-bottom: 20px;
	}

	.settings-label {
		display: block;
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--color-surface-text-muted, #94a3b8);
		margin-bottom: 8px;
	}

	.switch-stack {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.settings-action {
		width: 100%;
		padding: 9px 10px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 7px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 12.5px;
		font-weight: 500;
		cursor: pointer;
		transition: border-color 0.15s, background-color 0.15s, color 0.15s;
	}

	.settings-action:hover {
		border-color: color-mix(in srgb, var(--color-primary-400) 70%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 16%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.grid { display: grid; gap: 8px; }
	.grid-cols-2 { grid-template-columns: repeat(2, 1fr); }

	.font-btn {
		padding: 9px 8px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 7px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12px;
		cursor: pointer;
		transition: all 0.15s;
	}

	.font-btn:hover {
		border-color: color-mix(in srgb, var(--color-primary-400) 55%, transparent);
		color: var(--color-surface-text, #e2e8f0);
	}
	.font-btn.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 65%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 16%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.range-row {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.range-btn {
		width: 32px;
		height: 32px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 16px;
		cursor: pointer;
		transition: all 0.15s;
	}

	.range-btn:hover { border-color: var(--color-primary-500, #22c55e); }

	.range-input {
		flex: 1;
		height: 4px;
		appearance: none;
		background: var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 2px;
		cursor: pointer;
	}

	.range-input::-webkit-slider-thumb {
		appearance: none;
		width: 16px;
		height: 16px;
		background: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		cursor: pointer;
	}

	.range-input-full {
		width: 100%;
		height: 4px;
		appearance: none;
		background: var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 2px;
		cursor: pointer;
	}

	.range-input-full::-webkit-slider-thumb {
		appearance: none;
		width: 16px;
		height: 16px;
		background: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		cursor: pointer;
	}

	.button-group {
		display: flex;
		gap: 4px;
	}

	.option-btn {
		flex: 1;
		padding: 8px 10px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 7px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12px;
		font-weight: 500;
		cursor: pointer;
		transition: all 0.15s;
	}

	.option-btn:hover {
		border-color: color-mix(in srgb, var(--color-primary-400) 55%, transparent);
		color: var(--color-surface-text, #e2e8f0);
	}
	.option-btn.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 65%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 16%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.theme-grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 8px;
	}

	.theme-btn {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 4px;
		padding: 8px;
		border: 2px solid transparent;
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 10px;
		cursor: pointer;
		transition: all 0.15s;
	}

	.theme-btn:hover { border-color: var(--color-surface-border, rgba(55, 65, 81, 0.6)); }
	.theme-btn.active { border-color: var(--color-primary-500, #22c55e); }

	.theme-custom-wrap {
		position: relative;
	}

	.theme-custom-wrap .theme-btn {
		width: 100%;
	}

	.theme-delete-btn {
		position: absolute;
		top: -6px;
		right: -6px;
		width: 20px;
		height: 20px;
		border: 1px solid rgba(248, 113, 113, 0.45);
		border-radius: 999px;
		background: rgba(127, 29, 29, 0.9);
		color: rgb(254, 202, 202);
		font-size: 14px;
		line-height: 1;
	}

	.theme-add-btn {
		border-style: dashed;
		border-color: var(--color-surface-border, rgba(55, 65, 81, 0.6));
	}

	.theme-add-icon {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		border-radius: 999px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		font-size: 18px;
	}



	.max-width-control {
		display: flex;
		align-items: center;
		gap: 4px;
	}

	.max-width-btn {
		width: 32px;
		height: 32px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 16px;
		cursor: pointer;
		transition: all 0.15s;
	}

	.max-width-btn:hover { border-color: var(--color-primary-500, #22c55e); }

	.max-width-input {
		width: 60px;
		height: 32px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 14px;
		text-align: center;
		padding: 0 4px;
	}

	.max-width-input:focus {
		outline: none;
		border-color: var(--color-primary-500, #22c55e);
	}

	.initial-loading-overlay {
		position: fixed;
		inset: 0;
		z-index: 9999;
		display: flex;
		align-items: center;
		justify-content: center;
		background: var(--color-surface-base, #0f172a);
	}

	.initial-loading-content {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 16px;
		text-align: center;
		max-width: 300px;
	}

	.initial-loading-logo {
		width: 64px;
		height: 64px;
		color: var(--color-primary-500, #22c55e);
		opacity: 0.8;
	}

	.initial-loading-logo svg {
		width: 100%;
		height: 100%;
	}

	.initial-loading-title {
		font-size: 16px;
		font-weight: 500;
		color: var(--color-surface-text, #e2e8f0);
		margin: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		max-width: 100%;
	}

	.initial-loading-spinner {
		width: 32px;
		height: 32px;
		border: 3px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-top-color: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		animation: spin 1s linear infinite;
	}

	.initial-loading-message {
		font-size: 14px;
		color: var(--color-surface-text-muted, #94a3b8);
		margin: 0;
	}

	@media (max-width: 768px) {
		.epub-reader {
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

		.nav-btn,
		.nav-close {
			width: 40px;
			height: 40px;
		}

		.icon,
		.icon-lg {
			width: 20px;
			height: 20px;
		}

		.continuous-container,
		.epub-container {
			min-width: 0;
		}

		.continuous-content {
			padding: 0 12px 24px;
		}

		.epub-container {
			padding: 0 8px;
		}

		.tap-zone {
			width: 30%;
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

		.initial-loading-content {
			max-width: 240px;
			padding: 0 16px;
		}

		.initial-loading-logo {
			width: 52px;
			height: 52px;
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
