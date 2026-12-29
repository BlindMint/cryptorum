<script lang="ts">
	import ReaderSwitch from '$lib/components/ReaderSwitch.svelte';
	import ReaderClock from '$lib/components/ReaderClock.svelte';
	import ReaderPageStepper from '$lib/components/ReaderPageStepper.svelte';
	import ReaderBookmarkRibbon from '$lib/components/ReaderBookmarkRibbon.svelte';
	import { requireReadableFile, fileResponseError, checkReaderDelivery } from '$lib/utils/file-availability';
	import { onMount, onDestroy } from 'svelte';
	import { get } from 'svelte/store';
	import { ZoomMode } from '@embedpdf/plugin-zoom';
	import { page } from '$app/stores';
	import { goto } from '$app/navigation';
	import { browser } from '$app/environment';
	import { defaultReaderSettings, readerSettings } from '$lib/stores/readerSettings';
	import type { PdfReaderSetting, PdfViewMode } from '$lib/stores/readerSettings';
	import { normalizeBookFormat } from '$lib/utils/book-formats';
	import { getReaderDisplayTitle } from '$lib/utils/reader-title';
	import { toggleReaderFullscreen } from '$lib/utils/fullscreen';
	import EmbedPDFViewer from '$lib/components/EmbedPDFViewer.svelte';
	import { shouldAdoptDocumentPageCount } from '$lib/components/embedpdf/restore';
	import {
		findOutlineTitleForPage,
		pdfBookmarkKey,
		type FlattenedPdfBookmark,
		type PdfLeftPanel,
		type PdfUserBookmark
	} from '$lib/components/embedpdf/viewerUtils';
	import ReaderProgressTrack from '$lib/components/ReaderProgressTrack.svelte';
	import {
		ReadingProgressController,
		readingPositionAsLegacy,
		selectReaderFile,
		type ReaderFile
	} from '$lib/services/reading-progress';

	let book = $state<any>(null);
	let readerFiles = $state<any[]>([]);
	let loading = $state(true);
	let error = $state('');
	let readerErrorDetails = $state('');
	let currentPage = $state(1);
	let numPages = $state(0);
	let savedProgress = $state<any>(null);
	let requestedFormat = $state('pdf');
	let activeFile = $state<ReaderFile | null>(null);
	let progressController: ReadingProgressController | null = null;
	let embedPdfProgressReady = $state(false);
	let embedPdfInitialPage = $state(1);
	let embedPdfViewerReady = $state(false);
	let embedPdfScroll: any = null;
	let embedPdfZoomScope = $state<any>(null);
	let embedPdfRotateScope = $state<any>(null);
	let embedPdfExportScope = $state<any>(null);
	let embedPdfPrintScope = $state<any>(null);
	let unsubscribeEmbedPdfZoomState: (() => void) | null = null;
	let embedPdfRestoringInitialPage = false;
	let embedPdfRestoreTimers: ReturnType<typeof setTimeout>[] = [];
	let leftPanel = $state<PdfLeftPanel>('none');
	let lastLeftPanel = $state<Exclude<PdfLeftPanel, 'none'>>('thumbnails');
	const embedPdfSidebarOpen = $derived(leftPanel !== 'none');
	let rightSidebarOpen = $state(false);
	let pdfLoadRetryToken = $state(0);
	let progressLoaded = false;
	let wasPageInterrupted = false;
	let userBookmarks = $state<PdfUserBookmark[]>([]);
	let bookmarkSaving = $state(false);
	let pdfOutline = $state<FlattenedPdfBookmark[]>([]);

	const initialPdfSettings: PdfReaderSetting = { ...defaultReaderSettings.pdf, ...get(readerSettings).pdf };
	let settings = $state<PdfReaderSetting>(initialPdfSettings);
	let showReaderClock = $state(Boolean(get(readerSettings).showReaderClock));
	let topBarHideTimeout: ReturnType<typeof setTimeout> | null = null;

	const currentBookmarkKey = $derived(pdfBookmarkKey(currentPage));
	const activeBookmark = $derived(
		userBookmarks.find((entry) => entry.cfi === currentBookmarkKey) ?? null
	);
	const isCurrentPageBookmarked = $derived(activeBookmark !== null);

	let topBarVisible = $state(false);
	let preserveChromeAfterSeekUntil = 0;
	let sessionEnded = false;
	let handlePageExit: (() => void) | null = null;
	let pdfReaderEl = $state<HTMLDivElement | null>(null);
	let isRestoringProgress = false;
	let pdfResumeSettled = false;
	let progressSaveTimer: ReturnType<typeof setTimeout> | null = null;
	let lastSavedPage = 0;
	let closeTasksStarted = false;
	let readerClosing = false;
	let isDraggingProgress = $state(false);
	let pendingProgressPage = $state<number | null>(null);
	let progressPreviewPage = $state<number | null>(null);
	let pdfProgressBarEl = $state<HTMLElement | null>(null);
	let activeProgressPointerId: number | null = null;
	let currentZoomPercent = $state<number | null>(null);
	let currentZoomLevel = $state<number | string | null>(null);
	let loadedBookKey = '';
	let bookLoadToken = 0;

	const progress = $derived(numPages > 1 ? ((currentPage - 1) / (numPages - 1)) * 100 : numPages === 1 ? 100 : 0);
	const progressPreviewProgress = $derived(
		progressPreviewPage !== null && numPages > 1
			? ((progressPreviewPage - 1) / (numPages - 1)) * 100
			: progressPreviewPage !== null && numPages === 1
				? 100
				: 0
	);
	const progressPreviewLabel = $derived(
		progressPreviewPage !== null && numPages > 0
			? `Page ${progressPreviewPage} / ${numPages} • ${Math.round(numPages > 1 ? ((progressPreviewPage - 1) / (numPages - 1)) * 100 : 100)}%`
			: ''
	);
	const progressPreviewDetail = $derived(
		progressPreviewPage !== null ? findOutlineTitleForPage(pdfOutline, progressPreviewPage) : ''
	);
	const readerChromeReady = $derived(embedPdfViewerReady && !loading && !error);
	const readerTitle = $derived(getReaderDisplayTitle(book, readerFiles, loading, requestedFormat));

	const topBarHideDelayMs = 2800;
	const scrollHideThresholdPx = 8;
	const seekScrollSuppressMs = 1400;
	const progressSaveDebounceMs = 750;
	const embedPdfDocumentId = 'cryptorum-pdf';
	const embedPdfRestoreDelays = [0, 120, 300, 650, 1200, 2200, 3600, 5600, 8200, 11500, 15500];

	const viewModeBgColors: Record<PdfViewMode, string> = {
		light: '#e5e7eb',
		dark: '#23262b',
		inverted: '#0d0f12',
		sepia: '#e8dec8'
	};

	function clampPage(page: number, totalPages = numPages) {
		const normalized = Math.max(1, Math.floor(page || 1));
		return totalPages > 0 ? Math.min(normalized, totalPages) : normalized;
	}

	function getSavedProgressPage() {
		if (savedProgress?.page > 0) {
			return clampPage(savedProgress.page, numPages);
		}

		if (
			typeof savedProgress?.percent === 'number' &&
			savedProgress.percent > 0 &&
			numPages > 0
		) {
			return clampPage(Math.round((savedProgress.percent / 100) * Math.max(0, numPages - 1)) + 1);
		}

		return 1;
	}

	function getSafeReturnPath(value: string | null) {
		if (!value) return null;
		if (!value.startsWith('/') || value.startsWith('//')) return null;
		if (value.startsWith('/login') || value.includes('/reader/')) return null;
		return value;
	}

	function getLaunchReturnPath() {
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

		return null;
	}

	function getReaderReturnUrl() {
		const launchReturnPath = getLaunchReturnPath();
		if (launchReturnPath) return launchReturnPath;

		return book?.id ? `/book/${book.id}` : '/library';
	}

	function getPdfDisplayTitle() {
		return readerTitle;
	}

	function getPdfSourceUrl() {
		if (!book?.id) return '';
		const params = new URLSearchParams();
		if (requestedFormat) {
			params.set('format', requestedFormat);
		}
		if (pdfLoadRetryToken > 0) {
			params.set('pdf_retry', String(pdfLoadRetryToken));
		}
		if (activeFile) {
			params.set('file_id', String(activeFile.id));
		}
		const query = params.toString();
		return `/api/books/${book.id}/file${query ? `?${query}` : ''}`;
	}

	function controlsNeedToStayVisible() {
		if (!readerChromeReady) return false;

		return (
			!settings.autoHideControls ||
			embedPdfSidebarOpen ||
			rightSidebarOpen ||
			isDraggingProgress
		);
	}

	function clearTopBarHideTimer() {
		if (topBarHideTimeout) {
			clearTimeout(topBarHideTimeout);
			topBarHideTimeout = null;
		}
	}

	function clearProgressSaveTimer() {
		if (progressSaveTimer) {
			clearTimeout(progressSaveTimer);
			progressSaveTimer = null;
		}
	}

	function clearEmbedPdfRestoreTimers() {
		embedPdfRestoreTimers.forEach((timer) => clearTimeout(timer));
		embedPdfRestoreTimers = [];
	}

	function queueProgressSave() {
		if (!book || isRestoringProgress || embedPdfRestoringInitialPage || !pdfResumeSettled || currentPage === lastSavedPage) return;
		clearProgressSaveTimer();
		progressSaveTimer = setTimeout(() => {
			progressSaveTimer = null;
			void saveProgress();
		}, progressSaveDebounceMs);
	}

	function hideTopBar() {
		if (!readerChromeReady) {
			topBarVisible = false;
			clearTopBarHideTimer();
			return;
		}
		if (controlsNeedToStayVisible()) return;
		topBarVisible = false;
	}

	function scheduleTopBarAutoHide() {
		clearTopBarHideTimer();
		if (!readerChromeReady) {
			topBarVisible = false;
			return;
		}
		if (controlsNeedToStayVisible()) return;

		topBarHideTimeout = setTimeout(() => {
			topBarHideTimeout = null;
			hideTopBar();
		}, topBarHideDelayMs);
	}

	function showTopBar(scheduleHide = true) {
		if (!readerChromeReady) {
			topBarVisible = false;
			clearTopBarHideTimer();
			return;
		}
		topBarVisible = true;
		if (scheduleHide) {
			scheduleTopBarAutoHide();
		} else {
			clearTopBarHideTimer();
		}
	}

	function toggleTopBarFromCenterTap() {
		if (
			!readerChromeReady ||
			!settings.autoHideControls ||
			embedPdfSidebarOpen ||
			rightSidebarOpen ||
			isDraggingProgress
		) {
			return;
		}
		if (topBarVisible) {
			clearTopBarHideTimer();
			topBarVisible = false;
		} else {
			showTopBar(false);
		}
	}

	function resetTopBarBehavior() {
		if (!readerChromeReady) {
			topBarVisible = false;
			clearTopBarHideTimer();
			return;
		}

		if (!settings.autoHideControls || controlsNeedToStayVisible()) {
			showTopBar(false);
			return;
		}

		showTopBar(true);
	}

	function preserveChromeAfterSeek() {
		preserveChromeAfterSeekUntil = performance.now() + seekScrollSuppressMs;
		showTopBar(false);
	}

	function handleEmbedPdfScrollActivity(delta: number, _scrollTop: number) {
		if (!settings.autoHideControls || controlsNeedToStayVisible()) return;

		if (performance.now() < preserveChromeAfterSeekUntil) {
			showTopBar(false);
			return;
		}

		if (delta > scrollHideThresholdPx) {
			hideTopBar();
		}
	}

	function restoreEmbedPdfSavedPage() {
		const targetPage = getSavedProgressPage();
		if (!embedPdfScroll || targetPage <= 1) return;
		if (numPages > 0 && targetPage > numPages) return;

		clearEmbedPdfRestoreTimers();
		embedPdfRestoringInitialPage = true;
		currentPage = targetPage;
		embedPdfInitialPage = targetPage;

		const attemptRestore = () => {
			if (!embedPdfScroll || !embedPdfRestoringInitialPage) return;
			try {
				const scopedScroll = embedPdfScroll.forDocument?.(embedPdfDocumentId);
				scopedScroll?.scrollToPage?.({
					pageNumber: targetPage,
					behavior: 'instant',
					alignY: 0
				});
			} catch (e) {
				console.warn('Failed to restore saved PDF page:', e);
				return;
			}
		};

		embedPdfRestoreTimers = embedPdfRestoreDelays.map((delay) =>
			setTimeout(attemptRestore, delay)
		);
	}

	function navigateToPage(pageNum: number, behavior: ScrollBehavior = 'smooth', _save = true) {
		if (pageNum < 1 || (numPages > 0 && pageNum > numPages)) return;
		const targetPage = clampPage(pageNum);

		clearEmbedPdfRestoreTimers();
		embedPdfRestoringInitialPage = false;
		pdfResumeSettled = true;
		try {
			embedPdfScroll?.forDocument?.(embedPdfDocumentId)?.scrollToPage?.({
				pageNumber: targetPage,
				behavior,
				alignY: 0
			});
		} catch (e) {
			console.warn('Failed to navigate EmbedPDF page:', e);
		}
		// Progress is queued by handleEmbedPdfPageChange only after the viewport
		// reports the requested page. Never save this optimistic command target.
	}

	function jumpToPage(pageNum: number) {
		if (pageNum >= 1 && (numPages <= 0 || pageNum <= numPages)) {
			showTopBar(false);
			navigateToPage(pageNum, 'auto');
		}
	}

	function getProgressPageFromClientX(clientX: number) {
		if (!pdfProgressBarEl || numPages <= 0) return null;

		const trackEl = pdfProgressBarEl.querySelector<HTMLElement>('.reader-progress-track') ?? pdfProgressBarEl;
		const rect = trackEl.getBoundingClientRect();
		if (rect.width <= 0) return null;

		const x = clientX - rect.left;
		const percentage = Math.max(0, Math.min(1, x / rect.width));
		return clampPage(Math.round(percentage * Math.max(0, numPages - 1)) + 1, numPages);
	}

	function updateProgressDrag(clientX: number) {
		const newPage = getProgressPageFromClientX(clientX);
		if (newPage === null) return;

		pendingProgressPage = newPage;
		currentPage = newPage;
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
		if (numPages <= 0) return;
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
			jumpToPage(targetPage);
		}
		preserveChromeAfterSeek();
	}

	function cancelProgressPointer(e?: PointerEvent) {
		if (e && activeProgressPointerId !== null) {
			(e.currentTarget as HTMLElement).releasePointerCapture?.(activeProgressPointerId);
		} else if (pdfProgressBarEl && activeProgressPointerId !== null) {
			try {
				pdfProgressBarEl.releasePointerCapture?.(activeProgressPointerId);
			} catch {
				// Android may already have released capture when a system gesture interrupts touch input.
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
		finishProgressPointer(e);
	}

	function handleProgressPointerCancel(e: PointerEvent) {
		if (activeProgressPointerId !== null && e.pointerId !== activeProgressPointerId) return;
		cancelProgressPointer(e);
	}

	function recoverInterruptedPdfGesture() {
		cancelProgressPointer();
		preserveChromeAfterSeekUntil = 0;
	}

	function handleReaderVisibilityChange() {
		if (document.visibilityState === 'hidden') {
			wasPageInterrupted = true;
			recoverInterruptedPdfGesture();
			void saveProgress(true);
			return;
		}

		if (wasPageInterrupted) {
			wasPageInterrupted = false;
			if (embedPdfRestoringInitialPage) {
				restoreEmbedPdfSavedPage();
			}
		}
	}

	function handleReaderWindowBlur() {
		wasPageInterrupted = true;
		recoverInterruptedPdfGesture();
	}

	function handleReaderWindowFocus() {
		if (!wasPageInterrupted || document.visibilityState === 'hidden') return;
		wasPageInterrupted = false;
		if (embedPdfRestoringInitialPage) {
			restoreEmbedPdfSavedPage();
		}
	}

	function handleReaderPageShow(event: PageTransitionEvent) {
		if (!wasPageInterrupted && !event.persisted) return;
		wasPageInterrupted = false;
		if (embedPdfRestoringInitialPage) {
			restoreEmbedPdfSavedPage();
		}
	}

	function handleProgressBarKeydown(e: KeyboardEvent) {
		if (numPages <= 0) return;

		if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') {
			e.preventDefault();
			jumpToPage(Math.max(1, currentPage - 1));
			preserveChromeAfterSeek();
		} else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
			e.preventDefault();
			jumpToPage(Math.min(numPages, currentPage + 1));
			preserveChromeAfterSeek();
		} else if (e.key === 'Home') {
			e.preventDefault();
			jumpToPage(1);
			preserveChromeAfterSeek();
		} else if (e.key === 'End') {
			e.preventDefault();
			jumpToPage(numPages);
			preserveChromeAfterSeek();
		}
	}

	function isTextEntryTarget(target: EventTarget | null) {
		if (!(target instanceof HTMLElement)) return false;
		return !!target.closest('input, textarea, select, [contenteditable="true"]');
	}

	function handleKeydown(e: KeyboardEvent) {
		if (isTextEntryTarget(e.target)) {
			return;
		}

		if (e.key === 'Tab') {
			showTopBar(true);
		}

		if (e.key === 'Escape') {
			if (rightSidebarOpen) {
				rightSidebarOpen = false;
				resetTopBarBehavior();
			} else if (leftPanel !== 'none') {
				leftPanel = 'none';
				resetTopBarBehavior();
			} else {
				void closeReader();
			}
		}
	}

	function toggleFullscreen() {
		toggleReaderFullscreen(settings.useStandardFullscreen).catch(console.error);
	}

	function closeEmbedPdfSidebars() {
		leftPanel = 'none';
	}

	function togglePdfLeftSidebar() {
		rightSidebarOpen = false;
		leftPanel = leftPanel === 'none' ? lastLeftPanel : 'none';
		if (leftPanel !== 'none') {
			showTopBar(false);
		} else {
			resetTopBarBehavior();
		}
	}

	function handleLeftPanelChange(nextPanel: PdfLeftPanel) {
		leftPanel = nextPanel;
		if (nextPanel !== 'none') {
			lastLeftPanel = nextPanel;
			rightSidebarOpen = false;
			showTopBar(false);
		} else {
			resetTopBarBehavior();
		}
	}

	function closeRightSidebar() {
		if (!rightSidebarOpen) return;
		rightSidebarOpen = false;
		resetTopBarBehavior();
	}

	function toggleRightSidebar() {
		rightSidebarOpen = !rightSidebarOpen;
		if (rightSidebarOpen) {
			closeEmbedPdfSidebars();
			showTopBar(false);
		} else {
			resetTopBarBehavior();
		}
	}

	function updatePdfSetting<K extends keyof PdfReaderSetting>(key: K, value: PdfReaderSetting[K]) {
		settings = { ...settings, [key]: value };
		readerSettings.updatePdf({ [key]: value });
		resetTopBarBehavior();
	}

	function updateShowClock(value: boolean) {
		showReaderClock = value;
		readerSettings.update((s) => ({ ...s, showReaderClock: value }));
	}

	function resetPdfSettings() {
		settings = { ...defaultReaderSettings.pdf };
		readerSettings.resetToDefaults('pdf');
		resetTopBarBehavior();
	}

	function stepPdfPage(delta: number) {
		const target = clampPage(currentPage + delta);
		if (target !== currentPage) {
			navigateToPage(target, 'smooth');
			showTopBar(false);
		}
	}

	function zoomPdfOut() {
		embedPdfZoomScope?.zoomOut?.();
		showTopBar(false);
	}

	function zoomPdfIn() {
		embedPdfZoomScope?.zoomIn?.();
		showTopBar(false);
	}

	function setPdfZoomPercent(percent: number) {
		const clamped = Math.max(25, Math.min(300, Math.round(percent)));
		embedPdfZoomScope?.requestZoom?.(clamped / 100);
		showTopBar(false);
	}

	function applyPdfFitMode(mode: 'fit-page' | 'fit-width' | 'actual-size') {
		embedPdfZoomScope?.requestZoom?.(
			mode === 'fit-page' ? ZoomMode.FitPage : mode === 'fit-width' ? ZoomMode.FitWidth : 1
		);
		showTopBar(false);
	}

	function rotatePdfLeft() {
		embedPdfRotateScope?.rotateBackward?.();
		showTopBar(false);
	}

	function rotatePdfRight() {
		embedPdfRotateScope?.rotateForward?.();
		showTopBar(false);
	}

	function printPdf() {
		embedPdfPrintScope?.print?.();
		showTopBar(false);
	}

	async function loadPdfBookmarks(bookId: number) {
		try {
			const res = await fetch(`/api/books/${bookId}/bookmarks`, {
				credentials: 'same-origin',
				cache: 'no-store'
			});
			if (!res.ok) return;
			const data = await res.json();
			userBookmarks = Array.isArray(data) ? data : [];
		} catch {
			// Bookmarks are non-fatal if unavailable.
		}
	}

	async function toggleCurrentPageBookmark() {
		if (!book?.id || bookmarkSaving || currentPage < 1) return;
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
					userBookmarks = userBookmarks.filter((entry) => entry.id !== existing.id);
				}
			} else {
				const sectionTitle = findOutlineTitleForPage(pdfOutline, currentPage);
				const label = sectionTitle || `Page ${currentPage}`;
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
					userBookmarks = [
						{ id: created.id, cfi: key, label, created_at: Math.floor(Date.now() / 1000) },
						...userBookmarks
					];
				}
			}
		} catch (e) {
			console.warn('Failed to toggle PDF bookmark:', e);
		} finally {
			bookmarkSaving = false;
		}
	}

	async function deletePdfBookmarkById(bookmarkId: number) {
		if (!book?.id) return;
		try {
			const res = await fetch(`/api/books/${book.id}/bookmarks/${bookmarkId}`, {
				method: 'DELETE',
				credentials: 'same-origin'
			});
			if (res.ok) {
				userBookmarks = userBookmarks.filter((entry) => entry.id !== bookmarkId);
			}
		} catch (e) {
			console.warn('Failed to delete PDF bookmark:', e);
		}
	}

	function startCloseBackgroundTasks(defer = false) {
		if (closeTasksStarted) return;
		closeTasksStarted = true;
		clearProgressSaveTimer();

		const run = () => {
			void saveProgress(true);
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
		readerClosing = true;
		startCloseBackgroundTasks(true);
		void goto(targetUrl, { replaceState: true });
	}

	async function startSession() {
		if (!book?.id || !activeFile) return;
		progressController?.destroy();
		progressController = new ReadingProgressController({
			bookId: book.id,
			file: activeFile,
			channel: 'standard',
			readerMode: 'pdf'
		});
		const position = await progressController.start();
		savedProgress = readingPositionAsLegacy(position, 'pdf');
		if (savedProgress?.page > 0) lastSavedPage = savedProgress.page;
		progressLoaded = true;
	}

	async function endSession(keepalive = false, _timeoutMs = 0) {
		if (sessionEnded || !progressController) return;
		sessionEnded = true;
		await progressController.end(keepalive);
	}

	async function fetchPdfPageCount() {
		if (!book?.id) return;
		if (book.page_count > 0) {
			numPages = book.page_count;
			return;
		}

		try {
			const res = await fetch(
				`/api/books/${book.id}/pdf/pages?format=${encodeURIComponent(requestedFormat)}${activeFile ? `&file_id=${activeFile.id}` : ''}`,
				{ credentials: 'same-origin' }
			);
			if (!res.ok) return;
			const data = await res.json();
			if (data.pages > 0) {
				numPages = data.pages;
				book = { ...book, page_count: data.pages };
			}
		} catch (e) {
			console.warn('Failed to fetch PDF page count:', e);
		}
	}

	function applyDocumentPageCount(total?: number) {
		if (!shouldAdoptDocumentPageCount(total, Math.max(numPages, book?.page_count || 0))) return;
		if (total && total !== numPages) {
			numPages = total;
		}
	}

	async function saveProgress(_keepalive = false, _timeoutMs = 0) {
		if (!book || !progressController || error || !embedPdfViewerReady) return;
		if (!progressLoaded || !embedPdfProgressReady || embedPdfRestoringInitialPage || !pdfResumeSettled) return;
		clearProgressSaveTimer();
		const percent = numPages > 1 ? ((currentPage - 1) / (numPages - 1)) * 100 : numPages === 1 ? 100 : 0;
		await progressController.checkpoint({
			readerMode: 'pdf',
			percent,
			locator: { type: 'pdf_page', page: currentPage, total_pages: numPages },
			reachedEnd: numPages > 0 && currentPage === numPages
		});
		lastSavedPage = currentPage;
	}

	function handleEmbedPdfPageChange(pageNum: number, total?: number) {
		const previousNumPages = numPages;
		applyDocumentPageCount(total);

		if (
			previousNumPages <= 0 &&
			numPages > 0 &&
			!embedPdfRestoringInitialPage &&
			embedPdfInitialPage <= 1 &&
			savedProgress?.percent > 0
		) {
			const deferredTarget = getSavedProgressPage();
			if (deferredTarget > 1) {
				embedPdfInitialPage = deferredTarget;
				embedPdfRestoringInitialPage = true;
				pdfResumeSettled = false;
				restoreEmbedPdfSavedPage();
				return;
			}
		}

		if (embedPdfRestoringInitialPage && pageNum !== embedPdfInitialPage) {
			return;
		}

		if (embedPdfRestoringInitialPage && pageNum === embedPdfInitialPage) {
			if (pageNum !== currentPage) {
				currentPage = pageNum;
			}
			embedPdfViewerReady = true;
			topBarVisible = true;
			clearEmbedPdfRestoreTimers();
			embedPdfRestoringInitialPage = false;
			pdfResumeSettled = true;
			return;
		}

		if (pageNum !== currentPage) {
			currentPage = pageNum;
			queueProgressSave();
		}
	}

	function updateEmbedPdfZoomPercent() {
		const zoomState = embedPdfZoomScope?.getState?.();
		const zoomPercent = zoomState?.currentZoomLevel;
		const zoomLevel = zoomState?.zoomLevel;
		currentZoomPercent = typeof zoomPercent === 'number' ? Math.round(zoomPercent * 100) : null;
		currentZoomLevel = typeof zoomLevel === 'number' || typeof zoomLevel === 'string' ? zoomLevel : null;
	}

	function handleEmbedPdfReady(registry: any) {
		unsubscribeEmbedPdfZoomState?.();
		unsubscribeEmbedPdfZoomState = null;
		embedPdfScroll = registry.getPlugin?.('scroll')?.provides?.() ?? null;
		embedPdfZoomScope = registry.getPlugin?.('zoom')?.provides?.()?.forDocument?.(embedPdfDocumentId) ?? null;
		embedPdfRotateScope = registry.getPlugin?.('rotate')?.provides?.()?.forDocument?.(embedPdfDocumentId) ?? null;
		embedPdfExportScope = registry.getPlugin?.('export')?.provides?.()?.forDocument?.(embedPdfDocumentId) ?? null;
		embedPdfPrintScope = registry.getPlugin?.('print')?.provides?.()?.forDocument?.(embedPdfDocumentId) ?? null;
		updateEmbedPdfZoomPercent();
		unsubscribeEmbedPdfZoomState = embedPdfZoomScope?.onStateChange?.(() => {
			updateEmbedPdfZoomPercent();
		}) ?? null;
		embedPdfViewerReady = embedPdfInitialPage <= 1;
		topBarVisible = true;
		resetTopBarBehavior();
		if (embedPdfRestoringInitialPage) {
			restoreEmbedPdfSavedPage();
		}
	}

	async function handleEmbedPdfError(message: string) {
		try {
			await checkReaderDelivery(getPdfSourceUrl());
		} catch (failure) {
			error = failure instanceof Error ? failure.message : 'Unable to reach the library. Check your connection and try again.';
			return;
		}
		error = 'This document could not be opened. It may be damaged, password protected, or unsupported by this reader.';
		readerErrorDetails = message;
	}

	function resetPdfBookState() {
		if (progressController && !closeTasksStarted) {
			void saveProgress(true);
			void endSession(true);
		}
		progressController?.destroy();
		progressController = null;
		unsubscribeEmbedPdfZoomState?.();
		unsubscribeEmbedPdfZoomState = null;
		clearTopBarHideTimer();
		clearProgressSaveTimer();
		clearEmbedPdfRestoreTimers();
		book = null;
		readerFiles = [];
		activeFile = null;
		loading = true;
		error = '';
		readerErrorDetails = '';
		currentPage = 1;
		numPages = 0;
		savedProgress = null;
		embedPdfProgressReady = false;
		embedPdfInitialPage = 1;
		embedPdfViewerReady = false;
		embedPdfScroll = null;
		embedPdfZoomScope = null;
		embedPdfRotateScope = null;
		embedPdfExportScope = null;
		embedPdfPrintScope = null;
		embedPdfRestoringInitialPage = false;
		leftPanel = 'none';
		rightSidebarOpen = false;
		userBookmarks = [];
		pdfOutline = [];
		progressLoaded = false;
		pdfResumeSettled = false;
		lastSavedPage = 0;
		sessionEnded = false;
		closeTasksStarted = false;
		readerClosing = false;
	}

	async function loadPdfBook(bookId: string, routeFormat: string | null = null, routeFileId: string | null = null) {
		const token = ++bookLoadToken;
		const nextKey = `${bookId}:${normalizeBookFormat(routeFormat) || 'pdf'}:${routeFileId ?? ''}`;
		if (loadedBookKey && loadedBookKey !== nextKey) {
			resetPdfBookState();
		}
		loadedBookKey = nextKey;
		requestedFormat = normalizeBookFormat(routeFormat) || 'pdf';
		try {
			const [bookRes, filesRes] = await Promise.all([
				fetch(`/api/books/${bookId}`, { cache: 'no-store' }),
				fetch(`/api/books/${bookId}/files`, { cache: 'no-store' })
			]);
			if (token !== bookLoadToken) return;
			if (bookRes.ok) {
				book = await bookRes.json();
				if (!filesRes.ok) throw new Error(await fileResponseError(filesRes));
				if (filesRes.ok) {
					readerFiles = await filesRes.json();
				}
				if (token !== bookLoadToken) return;
				activeFile = selectReaderFile(readerFiles, requestedFormat, ['pdf'], routeFileId);
				requireReadableFile(activeFile);
				numPages = book.page_count || 0;
				void loadPdfBookmarks(Number(book.id));
				await startSession();
				if (token !== bookLoadToken) return;
				if (
					numPages <= 0 &&
					(savedProgress?.page > 0 || savedProgress?.percent > 0)
				) {
					await fetchPdfPageCount();
					if (token !== bookLoadToken) return;
				}
				currentPage = getSavedProgressPage();
				embedPdfInitialPage = currentPage;
				embedPdfRestoringInitialPage = embedPdfInitialPage > 1;
				pdfResumeSettled = embedPdfInitialPage <= 1 && (numPages > 0 || !(savedProgress?.percent > 0));
				embedPdfProgressReady = true;
			} else {
				error = await fileResponseError(bookRes);
			}
		} catch (e) {
			if (token !== bookLoadToken) return;
			console.error('Failed to load book:', e);
			error = e instanceof Error ? e.message : 'Failed to load book. Check your connection and try again.';
		} finally {
			if (token === bookLoadToken) {
				loading = false;
			}
		}
	}

	$effect(() => {
		const bookId = $page.params.bookID;
		const routeFormat = $page.url.searchParams.get('format');
		const routeFileId = $page.url.searchParams.get('file_id');
		const nextKey = `${bookId || ''}:${normalizeBookFormat(routeFormat) || 'pdf'}:${routeFileId ?? ''}`;
		if (!browser || !bookId || nextKey === loadedBookKey) return;
		void loadPdfBook(bookId, routeFormat, routeFileId);
	});

	onMount(() => {
		if (!browser) return;

		const unsubscribeReaderSettings = readerSettings.subscribe((s) => {
			settings = { ...defaultReaderSettings.pdf, ...s.pdf };
			showReaderClock = Boolean(s.showReaderClock);
			resetTopBarBehavior();
		});

		handlePageExit = () => {
			wasPageInterrupted = true;
			recoverInterruptedPdfGesture();
			if (closeTasksStarted) return;
			void saveProgress(true);
			void endSession(true);
		};
		window.addEventListener('pagehide', handlePageExit);
		window.addEventListener('beforeunload', handlePageExit);
		window.addEventListener('keydown', handleKeydown);
		window.addEventListener('blur', handleReaderWindowBlur);
		window.addEventListener('focus', handleReaderWindowFocus);
		window.addEventListener('pageshow', handleReaderPageShow);
		document.addEventListener('visibilitychange', handleReaderVisibilityChange);

		return () => {
			unsubscribeReaderSettings();
			window.removeEventListener('keydown', handleKeydown);
			window.removeEventListener('blur', handleReaderWindowBlur);
			window.removeEventListener('focus', handleReaderWindowFocus);
			window.removeEventListener('pageshow', handleReaderPageShow);
			document.removeEventListener('visibilitychange', handleReaderVisibilityChange);
			if (handlePageExit) {
				window.removeEventListener('pagehide', handlePageExit);
				window.removeEventListener('beforeunload', handlePageExit);
			}
		};
	});

	onDestroy(() => {
		readerClosing = true;
		unsubscribeEmbedPdfZoomState?.();
		clearTopBarHideTimer();
		clearProgressSaveTimer();
		clearEmbedPdfRestoreTimers();
		if (handlePageExit) {
			window.removeEventListener('pagehide', handlePageExit);
			window.removeEventListener('beforeunload', handlePageExit);
		}
		if (!closeTasksStarted) {
			void saveProgress(true);
			void endSession(true);
		}
		progressController?.destroy();
	});
</script>

<svelte:head>
	<title>{readerTitle === 'Loading...' ? 'Reading' : readerTitle} - Cryptorum</title>
</svelte:head>

<div
	bind:this={pdfReaderEl}
	class="pdf-reader"
	class:controls-hidden={!topBarVisible}
	class:reader-loading={!readerChromeReady}
	style="background-color: {viewModeBgColors[settings.viewMode]};"
	role="application"
>

	{#if readerChromeReady}
		<header class="top-nav" class:top-nav-hidden={!topBarVisible}>
			<div class="nav-left">
				<a
					href={getReaderReturnUrl()}
					onclick={closeReader}
					class="nav-btn nav-close"
					title="Close (Esc)"
					aria-label="Close reader"
				>
					<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
						<line x1="18" y1="6" x2="6" y2="18"></line>
						<line x1="6" y1="6" x2="18" y2="18"></line>
					</svg>
				</a>

				<button
					type="button"
					onclick={togglePdfLeftSidebar}
					class="nav-btn"
					class:active={embedPdfSidebarOpen}
					aria-expanded={embedPdfSidebarOpen}
					disabled={!embedPdfViewerReady}
					title="Navigation sidebar"
					aria-label="Toggle navigation sidebar"
				>
					<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
						<rect x="3" y="3" width="18" height="18" rx="2"></rect>
						<line x1="9" y1="3" x2="9" y2="21"></line>
					</svg>
				</button>

				<ReaderPageStepper
					{currentPage}
					totalPages={Math.max(numPages, currentPage)}
					disabled={!embedPdfViewerReady || numPages <= 0}
					onPrev={() => stepPdfPage(-1)}
					onNext={() => stepPdfPage(1)}
					onJump={(target) => jumpToPage(target)}
				/>

				<div class="desktop-zoom-group">
					<button
						type="button"
						class="nav-btn nav-btn-compact"
						onclick={zoomPdfOut}
						disabled={!embedPdfZoomScope}
						title="Zoom out"
						aria-label="Zoom out"
					>
						<svg class="icon-sm" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
							<line x1="5" y1="12" x2="19" y2="12"></line>
						</svg>
					</button>
					<button
						type="button"
						class="nav-btn nav-btn-compact"
						onclick={zoomPdfIn}
						disabled={!embedPdfZoomScope}
						title="Zoom in"
						aria-label="Zoom in"
					>
						<svg class="icon-sm" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
							<line x1="12" y1="5" x2="12" y2="19"></line>
							<line x1="5" y1="12" x2="19" y2="12"></line>
						</svg>
					</button>
				</div>
			</div>

			<div class="nav-center">
				<span class="book-title" title={getPdfDisplayTitle()}>{getPdfDisplayTitle()}</span>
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
				bind:element={pdfProgressBarEl}
				progress={progress}
				visible={topBarVisible}
				variant="top"
				interactive={true}
				showThumb={true}
				ariaLabel="Reading progress"
				ariaValueMin={1}
				ariaValueMax={Math.max(numPages, currentPage)}
				ariaValueNow={currentPage}
				previewLabel={progressPreviewLabel}
				previewDetail={progressPreviewDetail}
				previewProgress={progressPreviewProgress}
				onpointerdown={(e) => handleProgressPointerDown(e)}
				onpointerenter={(e) => handleProgressPointerEnter(e)}
				onpointerleave={() => clearProgressPreview()}
				onpointermove={(e) => handleProgressPointerMove(e)}
				onpointerup={(e) => handleProgressPointerUp(e)}
				onpointercancel={(e) => handleProgressPointerCancel(e)}
				onkeydown={(e) => handleProgressBarKeydown(e)}
			/>
		</header>

		<ReaderBookmarkRibbon
			bookmarked={isCurrentPageBookmarked}
			hidden={embedPdfSidebarOpen}
			topBarVisible={topBarVisible}
			disabled={bookmarkSaving}
			onclick={toggleCurrentPageBookmark}
		/>
	{/if}

	<div class="embedpdf-wrapper">
		{#if error}
			<div class="error-message">
				<p>{error}</p>
				{#if readerErrorDetails}<details><summary>Technical details</summary><p>{readerErrorDetails}</p></details>{/if}
				<button type="button" class="btn" onclick={() => window.location.reload()}>Try again</button>
				<a href={getReaderReturnUrl()} class="btn">Back to book</a>
			</div>
		{:else if book && embedPdfProgressReady}
			<div class="embedpdf-viewer-container">
				{#key `${book.id}:${requestedFormat}:${pdfLoadRetryToken}`}
				<EmbedPDFViewer
					src={getPdfSourceUrl()}
					title={getPdfDisplayTitle()}
					initialPage={embedPdfInitialPage}
					openingFitMode={settings.openingFitMode}
					viewMode={settings.viewMode}
					leftPanel={leftPanel}
					{userBookmarks}
					currentPageBookmarked={isCurrentPageBookmarked}
					{bookmarkSaving}
					onLeftPanelChange={handleLeftPanelChange}
					onToggleBookmark={toggleCurrentPageBookmark}
					onDeleteBookmark={deletePdfBookmarkById}
					onOutlineLoaded={(outline) => (pdfOutline = outline)}
					onScrollActivity={handleEmbedPdfScrollActivity}
					onPageChange={handleEmbedPdfPageChange}
					onReady={handleEmbedPdfReady}
					onDocumentCenterTap={toggleTopBarFromCenterTap}
					onError={handleEmbedPdfError}
					style="height: 100%; width: 100%;"
				/>
				{/key}
			</div>
		{/if}
		{#if !error && !embedPdfViewerReady}
			<div class="reader-loading-overlay" aria-live="polite">
				<div class="loading-spinner"></div>
				<p>{loading || !book ? 'Loading PDF...' : 'Preparing reader...'}</p>
			</div>
		{/if}
	</div>

		{#if readerChromeReady && rightSidebarOpen}
			<button
				type="button"
				class="sidebar-close-overlay"
				onclick={closeRightSidebar}
				aria-label="Close settings"
			></button>
		{/if}

		{#if readerChromeReady}
			<aside class="right-sidebar" class:open={rightSidebarOpen} aria-label="PDF reader settings">
				<div class="settings-content">
					<div class="settings-section">
						<div class="settings-heading">Change Mode</div>
						<div class="mode-toggle-group" role="radiogroup" aria-label="PDF view mode">
							<button
								type="button"
								class="mode-btn"
								class:active={settings.viewMode === 'light'}
								role="radio"
								aria-checked={settings.viewMode === 'light'}
								title="Light background"
								aria-label="Light mode"
								onclick={() => updatePdfSetting('viewMode', 'light')}
							>
								<svg class="mode-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<circle cx="12" cy="12" r="4"></circle>
									<path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"></path>
								</svg>
							</button>
							<button
								type="button"
								class="mode-btn"
								class:active={settings.viewMode === 'dark'}
								role="radio"
								aria-checked={settings.viewMode === 'dark'}
								title="Dark background (original colors)"
								aria-label="Dark mode"
								onclick={() => updatePdfSetting('viewMode', 'dark')}
							>
								<svg class="mode-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"></path>
								</svg>
							</button>
							<button
								type="button"
								class="mode-btn"
								class:active={settings.viewMode === 'inverted'}
								role="radio"
								aria-checked={settings.viewMode === 'inverted'}
								title="Extra dark (inverted pages)"
								aria-label="Extra dark inverted mode"
								onclick={() => updatePdfSetting('viewMode', 'inverted')}
							>
								<svg class="mode-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<circle cx="12" cy="12" r="9"></circle>
									<path d="M12 3a9 9 0 0 0 0 18z" fill="currentColor"></path>
								</svg>
							</button>
							<button
								type="button"
								class="mode-btn"
								class:active={settings.viewMode === 'sepia'}
								role="radio"
								aria-checked={settings.viewMode === 'sepia'}
								title="Sepia paper background"
								aria-label="Sepia mode"
								onclick={() => updatePdfSetting('viewMode', 'sepia')}
							>
								<svg class="mode-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M8 2h8l2 9H6l2-9z"></path>
									<path d="M12 11v9"></path>
									<path d="M8 20h8"></path>
								</svg>
							</button>
						</div>
						{#if settings.viewMode === 'dark'}
							<p class="mode-hint">
								Dark frame keeps original PDF colors. Choose <strong>Extra Dark</strong> (3rd icon) to invert white pages.
							</p>
						{/if}
					</div>

					<div class="settings-section">
						<div class="settings-heading-row">
							<span class="settings-heading">Page Size &amp; Scaling</span>
							<span class="zoom-readout">{currentZoomPercent == null ? 'Fit' : `${currentZoomPercent}%`}</span>
						</div>
						<div class="segmented-row segmented-3">
							<button
								type="button"
								class="seg-btn"
								class:active={currentZoomLevel === ZoomMode.FitPage || currentZoomLevel === 'fit-page'}
								disabled={!embedPdfZoomScope}
								onclick={() => applyPdfFitMode('fit-page')}
							>
								Fit Page
							</button>
							<button
								type="button"
								class="seg-btn"
								class:active={currentZoomLevel === ZoomMode.FitWidth || currentZoomLevel === 'fit-width'}
								disabled={!embedPdfZoomScope}
								onclick={() => applyPdfFitMode('fit-width')}
							>
								Fit Width
							</button>
							<button
								type="button"
								class="seg-btn"
								class:active={currentZoomLevel === 1}
								disabled={!embedPdfZoomScope}
								onclick={() => applyPdfFitMode('actual-size')}
							>
								100%
							</button>
						</div>

						<div class="zoom-stepper-row">
							<button
								type="button"
								class="step-pill"
								onclick={zoomPdfOut}
								disabled={!embedPdfZoomScope}
								aria-label="Zoom out"
							>−</button>
							<input
								type="range"
								min="50"
								max="300"
								step="5"
								value={currentZoomPercent ?? 100}
								disabled={!embedPdfZoomScope}
								aria-label="Zoom percentage"
								class="zoom-slider"
								oninput={(e) => setPdfZoomPercent(Number(e.currentTarget.value))}
							/>
							<button
								type="button"
								class="step-pill"
								onclick={zoomPdfIn}
								disabled={!embedPdfZoomScope}
								aria-label="Zoom in"
							>+</button>
						</div>

						<div class="settings-subrow">
							<span class="settings-sublabel">Opening fit</span>
							<div class="segmented-row segmented-2">
								<button
									type="button"
									class="seg-btn"
									class:active={settings.openingFitMode === 'fit-page'}
									onclick={() => updatePdfSetting('openingFitMode', 'fit-page')}
								>
									Fit Page
								</button>
								<button
									type="button"
									class="seg-btn"
									class:active={settings.openingFitMode === 'fit-width'}
									onclick={() => updatePdfSetting('openingFitMode', 'fit-width')}
								>
									Fit Width
								</button>
							</div>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-heading">Rotate</div>
						<div class="segmented-row segmented-2">
							<button
								type="button"
								class="seg-btn seg-icon-btn"
								onclick={rotatePdfLeft}
								disabled={!embedPdfRotateScope}
								title="Rotate counter-clockwise"
								aria-label="Rotate counter-clockwise"
							>
								<svg class="seg-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M3 12a9 9 0 1 0 3-6.7L3 8"></path>
									<path d="M3 3v5h5"></path>
								</svg>
								<span>90° CCW</span>
							</button>
							<button
								type="button"
								class="seg-btn seg-icon-btn"
								onclick={rotatePdfRight}
								disabled={!embedPdfRotateScope}
								title="Rotate clockwise"
								aria-label="Rotate clockwise"
							>
								<svg class="seg-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
									<path d="M21 12a9 9 0 1 1-3-6.7L21 8"></path>
									<path d="M21 3v5h-5"></path>
								</svg>
								<span>90° CW</span>
							</button>
						</div>
					</div>

					<div class="settings-section">
						<div class="settings-heading">Controls &amp; Display</div>
						<div class="switch-stack">
							<ReaderSwitch label="Auto-hide controls" checked={settings.autoHideControls} onchange={(value) => updatePdfSetting('autoHideControls', value)} />
							<ReaderSwitch label="Show clock" checked={showReaderClock} onchange={updateShowClock} />
							<ReaderSwitch label="Use browser fullscreen" checked={settings.useStandardFullscreen} onchange={(value) => updatePdfSetting('useStandardFullscreen', value)} />
						</div>
					</div>

					<div class="settings-section">
						<div class="action-row">
							<button type="button" class="settings-action" onclick={printPdf} disabled={!embedPdfPrintScope}>Print</button>
							<button type="button" class="settings-action" onclick={resetPdfSettings}>Reset defaults</button>
						</div>
					</div>
				</div>
			</aside>
		{/if}
</div>

<style>
	.pdf-reader {
		--reader-top-bar-height: 52px;
		position: fixed;
		inset: 0;
		z-index: 9999;
		display: block;
		font-family: system-ui, -apple-system, sans-serif;
		overflow: hidden;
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
		align-items: center;
		justify-content: center;
		min-width: 0;
		overflow: hidden;
		padding: 0 6px;
	}

	.desktop-zoom-group {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		margin-left: 4px;
		padding-left: 6px;
		border-left: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.55));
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

	.nav-btn-compact {
		width: 32px;
		height: 34px;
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

	.icon {
		width: 19px;
		height: 19px;
	}

	.icon-sm {
		width: 16px;
		height: 16px;
	}

	.book-title {
		display: block;
		width: 100%;
		overflow: hidden;
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 13px;
		font-weight: 500;
		line-height: 1.25;
		text-align: center;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.reader-loading-overlay {
		position: absolute;
		inset: 0;
		z-index: 200;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 12px;
		text-align: center;
		color: var(--color-surface-text-muted, #94a3b8);
		background: var(--color-surface-base, #0f172a);
	}

	.reader-loading-overlay p {
		margin: 0;
		font-size: 14px;
	}

	.loading-spinner {
		width: 48px;
		height: 48px;
		border: 3px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-top-color: var(--color-primary-500, #22c55e);
		border-radius: 50%;
		animation: spin 1s linear infinite;
	}

	@keyframes spin {
		to { transform: rotate(360deg); }
	}

	.error-message {
		text-align: center;
	}

	.error-message p {
		color: #ef4444;
		margin-bottom: 16px;
	}

	.btn {
		display: inline-block;
		padding: 8px 16px;
		background: var(--color-primary-500, #22c55e);
		color: white;
		border-radius: 6px;
		text-decoration: none;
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

	.right-sidebar.open {
		transform: translateX(0);
	}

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

	.settings-heading {
		margin-bottom: 8px;
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.08em;
		text-transform: uppercase;
	}

	.settings-heading-row {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		margin-bottom: 8px;
	}

	.settings-heading-row .settings-heading {
		margin-bottom: 0;
	}

	.zoom-readout {
		font-size: 12px;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		color: var(--color-surface-text, #e2e8f0);
	}

	.mode-toggle-group {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		gap: 4px;
		padding: 3px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.65));
		border-radius: 8px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.7));
	}

	.mode-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: 36px;
		border: 1px solid transparent;
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text-muted, #94a3b8);
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.mode-btn:hover {
		color: var(--color-surface-text, #e2e8f0);
		background: color-mix(in srgb, var(--color-surface-text) 7%, transparent);
	}

	.mode-btn.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 60%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 18%, var(--color-surface-base));
		color: var(--color-primary-300);
	}

	.mode-icon {
		width: 18px;
		height: 18px;
	}

	.mode-hint {
		margin: 8px 0 0;
		padding: 8px 10px;
		border: 1px solid color-mix(in srgb, var(--color-primary-500) 30%, transparent);
		border-radius: 7px;
		background: color-mix(in srgb, var(--color-primary-500) 9%, var(--color-surface-overlay));
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 11.5px;
		line-height: 1.45;
	}

	.mode-hint strong {
		color: var(--color-surface-text, #e2e8f0);
		font-weight: 600;
	}

	.segmented-row {
		display: grid;
		gap: 4px;
	}

	.segmented-3 {
		grid-template-columns: repeat(3, minmax(0, 1fr));
	}

	.segmented-2 {
		grid-template-columns: repeat(2, minmax(0, 1fr));
	}

	.seg-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		height: 34px;
		padding: 0 8px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.65));
		border-radius: 7px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12px;
		font-weight: 500;
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.seg-btn:hover:not(:disabled) {
		color: var(--color-surface-text, #e2e8f0);
		border-color: color-mix(in srgb, var(--color-primary-400) 55%, transparent);
	}

	.seg-btn.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 65%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 16%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.seg-btn:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}

	.seg-icon {
		width: 15px;
		height: 15px;
	}

	.zoom-stepper-row {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-top: 10px;
	}

	.step-pill {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 34px;
		height: 32px;
		flex-shrink: 0;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.65));
		border-radius: 7px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 16px;
		line-height: 1;
		cursor: pointer;
	}

	.step-pill:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 60%, transparent);
		color: var(--color-primary-300);
	}

	.step-pill:disabled {
		opacity: 0.35;
		cursor: not-allowed;
	}

	.zoom-slider {
		flex: 1;
		min-width: 0;
		accent-color: var(--color-primary-500, #f97316);
		cursor: pointer;
	}

	.settings-subrow {
		margin-top: 12px;
	}

	.settings-sublabel {
		display: block;
		margin-bottom: 6px;
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 12px;
	}

	.switch-stack {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.action-row {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 8px;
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

	.settings-action:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 70%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 16%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.settings-action:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}

	@media (max-width: 1024px) {
		.desktop-zoom-group {
			display: none;
		}
	}

	@media (max-width: 768px) {
		.pdf-reader {
			--reader-top-bar-height: 56px;
		}

		.top-nav {
			column-gap: 6px;
			padding: 0 6px;
		}

		.nav-btn {
			width: 40px;
			height: 40px;
		}

		.icon {
			width: 20px;
			height: 20px;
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

	/* EmbedPDF layout */
	.embedpdf-wrapper {
		position: absolute;
		inset: 0;
		background: var(--color-surface-base, #0f172a);
		z-index: 50;
	}

	.embedpdf-viewer-container {
		position: absolute;
		inset: 0;
		overflow: hidden;
	}
</style>
