<script lang="ts">
	import { onDestroy, tick } from 'svelte';
	import { createPluginRegistration, type PluginRegistry } from '@embedpdf/core';
	import { EmbedPDF } from '@embedpdf/core/svelte';
	import { usePdfiumEngine } from '@embedpdf/engines/svelte';
	import { MatchFlag, type SearchResult } from '@embedpdf/models';
	import pdfiumWasmUrl from '@embedpdf/pdfium/pdfium.wasm?url';
	import { DocumentManagerPluginPackage, DocumentContent } from '@embedpdf/plugin-document-manager/svelte';
	import type { DocumentManagerCapability } from '@embedpdf/plugin-document-manager';
	import { ViewportPluginPackage, Viewport } from '@embedpdf/plugin-viewport/svelte';
	import { ScrollPluginPackage, Scroller, ScrollStrategy } from '@embedpdf/plugin-scroll/svelte';
	import type { ScrollCapability } from '@embedpdf/plugin-scroll';
	import { RenderPluginPackage, RenderLayer } from '@embedpdf/plugin-render/svelte';
	import { TilingPluginPackage, TilingLayer } from '@embedpdf/plugin-tiling/svelte';
	import { ZoomPluginPackage, ZoomMode, type ZoomCapability, type ZoomScope } from '@embedpdf/plugin-zoom/svelte';
	import { RotatePluginPackage, Rotate } from '@embedpdf/plugin-rotate/svelte';
	import { InteractionManagerPluginPackage, GlobalPointerProvider, PagePointerProvider } from '@embedpdf/plugin-interaction-manager/svelte';
	import { SelectionPluginPackage, SelectionLayer } from '@embedpdf/plugin-selection/svelte';
	import { SearchPluginPackage, SearchLayer, type SearchCapability, type SearchScope } from '@embedpdf/plugin-search/svelte';
	import { ThumbnailPluginPackage, ThumbnailsPane, ThumbImg } from '@embedpdf/plugin-thumbnail/svelte';
	import { BookmarkPluginPackage, type BookmarkCapability } from '@embedpdf/plugin-bookmark';
	import { ExportPluginPackage } from '@embedpdf/plugin-export/svelte';
	import { PrintPluginPackage } from '@embedpdf/plugin-print/svelte';
	import ReaderTabs from '$lib/components/ReaderTabs.svelte';
	import { EMBEDPDF_DOCUMENT_ID } from './embedpdf/constants';
	import { didRestoreLand, pageToRestore } from './embedpdf/restore';
	import {
		PDF_BUFFER_PAGES,
		flattenPdfBookmarks,
		getBaseRenderLayerScale,
		parsePdfBookmarkPage,
		shouldEnableTilingOverlay,
		type FlattenedPdfBookmark,
		type PdfLeftPanel,
		type PdfUserBookmark
	} from './embedpdf/viewerUtils';
	import type { PdfViewMode } from '$lib/stores/readerSettings';

	interface Props {
		src: string;
		title?: string;
		initialPage?: number;
		openingFitMode?: 'fit-page' | 'fit-width';
		viewMode?: PdfViewMode;
		leftPanel?: PdfLeftPanel;
		userBookmarks?: PdfUserBookmark[];
		currentPageBookmarked?: boolean;
		bookmarkSaving?: boolean;
		onLeftPanelChange?: (panel: PdfLeftPanel) => void;
		onToggleBookmark?: () => void;
		onDeleteBookmark?: (id: number) => void;
		onOutlineLoaded?: (outline: FlattenedPdfBookmark[]) => void;
		onScrollActivity?: (delta: number, scrollTop: number) => void;
		onPageChange?: (page: number, totalPages: number) => void;
		onReady?: (registry: PluginRegistry) => void;
		onDocumentCenterTap?: () => void;
		onError?: (error: string) => void;
		style?: string;
	}

	let {
		src,
		title = '',
		initialPage = 1,
		openingFitMode = 'fit-page',
		viewMode = 'dark',
		leftPanel = 'none',
		userBookmarks = [],
		currentPageBookmarked = false,
		bookmarkSaving = false,
		onLeftPanelChange,
		onToggleBookmark,
		onDeleteBookmark,
		onOutlineLoaded,
		onScrollActivity,
		onPageChange,
		onReady,
		onDocumentCenterTap,
		onError,
		style = 'height: 100%; width: 100%;'
	}: Props = $props();

	const documentId = EMBEDPDF_DOCUMENT_ID;
	const MIN_PDF_ZOOM = 0.25;
	const MAX_PDF_ZOOM = 5;
	const MAX_RESTORE_ATTEMPTS = 12;

	const pdfEngine = usePdfiumEngine({
		wasmUrl: pdfiumWasmUrl,
		worker: true
	});

	let initError = $state<string | null>(null);
	let destroyed = false;
	let restoredInitialPage = false;
	let layoutReadySeen = false;
	let restoreAttempts = 0;
	let unsubscribeScroll: (() => void) | null = null;
	let unsubscribeLayoutReady: (() => void) | null = null;
	let unsubscribeZoom: (() => void) | null = null;
	let unsubscribeSearchState: (() => void) | null = null;
	let unsubscribeDocError: (() => void) | null = null;
	let restoreTimers: ReturnType<typeof setTimeout>[] = [];
	let thumbnailJumpTimers: ReturnType<typeof setTimeout>[] = [];
	let pointerDownPos: { id: number; x: number; y: number } | null = null;
	let lastViewportScrollTop = 0;

	let embedPdfContainerEl = $state<HTMLDivElement | null>(null);
	let searchInputEl = $state<HTMLInputElement | null>(null);

	let embedPdfScroll: ScrollCapability | null = null;
	let embedPdfZoomScope: ZoomScope | null = null;
	let embedPdfSearchScope: SearchScope | null = null;
	let embedPdfThumbnailScope: any = null;
	let embedPdfBookmarkCapability: BookmarkCapability | null = null;

	let currentScale = $state(1);
	let embedPdfCurrentPage = $state(1);
	let bookmarks = $state<FlattenedPdfBookmark[]>([]);
	let bookmarksLoaded = $state(false);
	let bookmarksLoading = $state(false);

	let searchQuery = $state('');
	let searchMatchCase = $state(false);
	let searchWholeWord = $state(false);
	let searchLoading = $state(false);
	let searchResults = $state<SearchResult[]>([]);
	let activeSearchIndex = $state(-1);
	let lastExecutedSearch = $state('');

	const useTilingOverlay = $derived(shouldEnableTilingOverlay(currentScale));
	const baseRenderScale = $derived(getBaseRenderLayerScale(currentScale));
	const leftSidebarTabs = [
		{
			id: 'thumbnails' as const,
			label: 'Pages',
			iconOnly: true,
			iconPath: 'M3 3h7v7H3zM14 3h7v7h-7zM14 14h7v7h-7zM3 14h7v7H3z'
		},
		{
			id: 'outline' as const,
			label: 'Table of Contents',
			iconOnly: true,
			iconPath: 'M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01'
		},
		{
			id: 'search' as const,
			label: 'Search',
			iconOnly: true,
			iconPath: 'M11 3a8 8 0 1 0 0 16 8 8 0 0 0 0-16Zm10 18-4.35-4.35'
		},
		{
			id: 'bookmarks' as const,
			label: 'Bookmarks',
			iconOnly: true,
			iconPath: 'M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2Z'
		}
	] as const;

	const sortedUserBookmarks = $derived.by(() =>
		userBookmarks
			.map((bm) => ({ ...bm, pageNumber: parsePdfBookmarkPage(bm.cfi) }))
			.filter((bm): bm is PdfUserBookmark & { pageNumber: number } => bm.pageNumber !== null)
			.sort((a, b) => a.pageNumber - b.pageNumber)
	);

	// Build plugins once per mounted viewer instance (parent uses {#key} on book/format changes).
	function createViewerPlugins(
		sourceUrl: string,
		docTitle: string,
		fitMode: 'fit-page' | 'fit-width'
	) {
		const safeName = docTitle ? `${docTitle.replace(/[\\/:*?"<>|]+/g, '_')}.pdf` : 'document.pdf';
		return [
			createPluginRegistration(DocumentManagerPluginPackage, {
				initialDocuments: [
					{
						url: sourceUrl,
						documentId,
						name: safeName,
						autoActivate: true,
						mode: 'range-request',
						requestOptions: {
							credentials: 'same-origin'
						}
					}
				],
				maxDocuments: 1
			}),
			createPluginRegistration(ViewportPluginPackage, {
				viewportGap: 16
			}),
			createPluginRegistration(ScrollPluginPackage, {
				defaultStrategy: ScrollStrategy.Vertical,
				defaultBufferSize: PDF_BUFFER_PAGES,
				defaultPageGap: 12
			}),
			createPluginRegistration(RenderPluginPackage, {
				withAnnotations: false,
				withForms: false,
				defaultImageType: 'image/webp',
				defaultImageQuality: 0.92
			}),
			createPluginRegistration(TilingPluginPackage, {
				tileSize: 768,
				overlapPx: 2,
				extraRings: 1,
				defaultImageType: 'image/webp'
			}),
			createPluginRegistration(ZoomPluginPackage, {
				defaultZoomLevel: fitMode === 'fit-width' ? ZoomMode.FitWidth : ZoomMode.FitPage,
				minZoom: MIN_PDF_ZOOM,
				maxZoom: MAX_PDF_ZOOM
			}),
			createPluginRegistration(RotatePluginPackage),
			createPluginRegistration(InteractionManagerPluginPackage),
			createPluginRegistration(SelectionPluginPackage),
			createPluginRegistration(SearchPluginPackage, {
				showAllResults: true
			}),
			createPluginRegistration(ThumbnailPluginPackage, {
				width: 140,
				gap: 10,
				buffer: 4,
				labelHeight: 20,
				autoScroll: true,
				scrollBehavior: 'instant'
			}),
			createPluginRegistration(BookmarkPluginPackage),
			createPluginRegistration(ExportPluginPackage, {
				defaultFileName: safeName
			}),
			createPluginRegistration(PrintPluginPackage)
		];
	}

	// Capture initial mount props cleanly without reactive warnings.
	const initialMountSrc = (() => src)();
	const initialMountTitle = (() => title)();
	const initialMountFitMode = (() => openingFitMode)();
	const plugins = createViewerPlugins(initialMountSrc, initialMountTitle, initialMountFitMode);

	function clearRestoreTimers() {
		restoreTimers.forEach((timer) => clearTimeout(timer));
		restoreTimers = [];
	}

	function clearThumbnailJumpTimers() {
		thumbnailJumpTimers.forEach((timer) => clearTimeout(timer));
		thumbnailJumpTimers = [];
	}

	function closeLeftPanel() {
		if (leftPanel !== 'none') {
			onLeftPanelChange?.('none');
		}
	}

	function scheduleThumbnailSidebarJump() {
		if (destroyed || typeof window === 'undefined' || !embedPdfThumbnailScope) return;
		clearThumbnailJumpTimers();
		thumbnailJumpTimers = [0, 50, 140].map((delay) =>
			setTimeout(() => {
				if (destroyed) return;
				embedPdfThumbnailScope?.scrollToThumb?.(Math.max(0, embedPdfCurrentPage - 1));
			}, delay)
		);
	}

	async function loadBookmarksIfNeeded() {
		if (bookmarksLoaded || bookmarksLoading || !embedPdfBookmarkCapability) return;
		bookmarksLoading = true;
		try {
			const scope = embedPdfBookmarkCapability.forDocument(documentId);
			const result = await scope.getBookmarks().toPromise();
			if (destroyed) return;
			bookmarks = flattenPdfBookmarks(result?.bookmarks ?? []);
			bookmarksLoaded = true;
			onOutlineLoaded?.(bookmarks);
		} catch (e) {
			console.warn('Failed to load PDF bookmarks:', e);
			bookmarks = [];
			bookmarksLoaded = true;
			onOutlineLoaded?.([]);
		} finally {
			bookmarksLoading = false;
		}
	}

	function jumpToPage(pageNumber: number) {
		if (!embedPdfScroll || pageNumber < 1) return;
		try {
			embedPdfScroll.forDocument(documentId).scrollToPage({
				pageNumber,
				behavior: 'auto',
				alignY: 0
			});
		} catch (e) {
			console.warn('Failed to jump to PDF page:', e);
		}
	}

	function buildSearchFlags(): MatchFlag[] {
		const flags: MatchFlag[] = [];
		if (searchMatchCase) flags.push(MatchFlag.MatchCase);
		if (searchWholeWord) flags.push(MatchFlag.MatchWholeWord);
		return flags;
	}

	function runSearch(force = false) {
		if (!embedPdfSearchScope) return;
		const keyword = searchQuery.trim();
		if (!keyword) {
			embedPdfSearchScope.stopSearch();
			searchResults = [];
			activeSearchIndex = -1;
			searchLoading = false;
			lastExecutedSearch = '';
			return;
		}
		const flags = buildSearchFlags();
		const searchKey = `${keyword}|${flags.join(',')}`;
		if (!force && searchKey === lastExecutedSearch && searchResults.length > 0) {
			nextSearchResult();
			return;
		}
		lastExecutedSearch = searchKey;
		searchLoading = true;
		embedPdfSearchScope.startSearch();
		embedPdfSearchScope.setFlags(flags);
		embedPdfSearchScope.setShowAllResults(true);
		embedPdfSearchScope.searchAllPages(keyword).wait(
			(res) => {
				if (destroyed) return;
				searchResults = res.results ?? [];
				searchLoading = false;
				if (searchResults.length > 0) {
					goToSearchResult(0);
				} else {
					activeSearchIndex = -1;
				}
			},
			() => {
				if (!destroyed) searchLoading = false;
			}
		);
	}

	function clearSearch() {
		searchQuery = '';
		lastExecutedSearch = '';
		searchResults = [];
		activeSearchIndex = -1;
		searchLoading = false;
		embedPdfSearchScope?.stopSearch();
		searchInputEl?.focus();
	}

	function goToSearchResult(index: number) {
		if (!embedPdfSearchScope || index < 0 || index >= searchResults.length) return;
		embedPdfSearchScope.goToResult(index);
		activeSearchIndex = index;
		const hit = searchResults[index];
		if (hit) {
			jumpToPage(hit.pageIndex + 1);
		}
	}

	function nextSearchResult() {
		if (!embedPdfSearchScope || searchResults.length === 0) return;
		const nextIdx = (activeSearchIndex + 1) % searchResults.length;
		goToSearchResult(nextIdx);
	}

	function prevSearchResult() {
		if (!embedPdfSearchScope || searchResults.length === 0) return;
		const prevIdx = (activeSearchIndex - 1 + searchResults.length) % searchResults.length;
		goToSearchResult(prevIdx);
	}

	function handleSearchKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter') {
			event.preventDefault();
			if (event.shiftKey) {
				prevSearchResult();
			} else {
				runSearch(false);
			}
		} else if (event.key === 'Escape') {
			event.preventDefault();
			closeLeftPanel();
		}
	}

	function handleSearchShortcutKeydown(event: KeyboardEvent) {
		if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === 'f') {
			event.preventDefault();
			event.stopPropagation();
			if (leftPanel === 'search') {
				searchInputEl?.focus();
				searchInputEl?.select();
			} else {
				onLeftPanelChange?.('search');
			}
		}
	}

	function handleViewportScroll(event: Event) {
		const target = event.currentTarget as HTMLElement | null;
		if (!target) return;
		const nextTop = target.scrollTop;
		const delta = nextTop - lastViewportScrollTop;
		lastViewportScrollTop = nextTop;
		if (delta !== 0) {
			onScrollActivity?.(delta, nextTop);
		}
	}

	function handleEmbedPdfWheelZoom(event: WheelEvent) {
		if ((!event.ctrlKey && !event.metaKey) || !embedPdfZoomScope) return;
		event.preventDefault();
		event.stopPropagation();
		if (event.deltaY > 0) {
			embedPdfZoomScope.zoomOut();
		} else if (event.deltaY < 0) {
			embedPdfZoomScope.zoomIn();
		}
	}

	function isInteractiveOrSidebarTarget(target: EventTarget | null) {
		if (!(target instanceof Element)) return false;
		return !!target.closest(
			'button, a, input, textarea, select, label, [contenteditable="true"], [role="button"], .pdf-left-sidebar'
		);
	}

	function hasActiveTextSelection(): boolean {
		const sel = typeof window !== 'undefined' ? window.getSelection()?.toString().trim() : '';
		return Boolean(sel);
	}

	function isCenterTap(event: PointerEvent) {
		if (!embedPdfContainerEl) return false;
		const rect = embedPdfContainerEl.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) return false;
		const xRatio = (event.clientX - rect.left) / rect.width;
		const yRatio = (event.clientY - rect.top) / rect.height;
		return xRatio > 0.28 && xRatio < 0.72 && yRatio > 0.12 && yRatio < 0.88;
	}

	function handlePointerDown(event: PointerEvent) {
		if (!event.isPrimary) return;
		pointerDownPos = { id: event.pointerId, x: event.clientX, y: event.clientY };
	}

	function handlePointerUp(event: PointerEvent) {
		const start = pointerDownPos;
		pointerDownPos = null;
		if (!event.isPrimary || isInteractiveOrSidebarTarget(event.target)) return;
		if (start && start.id === event.pointerId && Math.hypot(event.clientX - start.x, event.clientY - start.y) > 8) {
			return;
		}
		if (hasActiveTextSelection()) return;

		if (leftPanel !== 'none') {
			closeLeftPanel();
			return;
		}

		if (isCenterTap(event)) {
			onDocumentCenterTap?.();
		}
	}

	function reportMeasuredPage(
		scopedScroll: ReturnType<ScrollCapability['forDocument']>,
		totalPages?: number
	) {
		const targetPage = Math.max(1, Math.floor(initialPage || 1));
		let measuredPage: number;
		let metrics: ReturnType<typeof scopedScroll.getMetrics>;

		try {
			metrics = scopedScroll.getMetrics();
			measuredPage = metrics.currentPage;
		} catch {
			return false;
		}

		if (!restoredInitialPage && targetPage > 1) {
			if (!didRestoreLand(measuredPage, targetPage, metrics.pageVisibilityMetrics)) {
				return false;
			}
			restoredInitialPage = true;
			clearRestoreTimers();
			measuredPage = targetPage;
		}

		embedPdfCurrentPage = measuredPage;
		onPageChange?.(measuredPage, scopedScroll.getTotalPages() || totalPages || 0);
		return true;
	}

	function restoreInitialPage(scroll: ScrollCapability, totalPages?: number, delay = 0) {
		if (destroyed) return;
		const targetPage = Math.max(1, Math.floor(initialPage || 1));
		if (restoredInitialPage || targetPage <= 1) return;

		const restorePage = pageToRestore(targetPage, totalPages);

		const settleRestoreFallback = (latestTotal?: number) => {
			if (destroyed || restoredInitialPage) return;
			restoredInitialPage = true;
			clearRestoreTimers();
			let fallbackPage = restorePage;
			let resolvedTotal = latestTotal || totalPages || 0;
			try {
				const scopedScroll = scroll.forDocument(documentId);
				resolvedTotal = scopedScroll.getTotalPages() || resolvedTotal;
				fallbackPage = scopedScroll.getMetrics().currentPage || Math.min(restorePage, resolvedTotal || restorePage);
			} catch {
				// Use best known page when document metrics are unavailable.
			}
			embedPdfCurrentPage = fallbackPage;
			onPageChange?.(fallbackPage, resolvedTotal);
		};

		const retryRestore = () => {
			if (destroyed || restoredInitialPage) return;
			clearRestoreTimers();
			let latestTotal = totalPages;
			try {
				latestTotal = scroll.forDocument(documentId).getTotalPages() || totalPages;
			} catch {
				// Keep last known total.
			}
			if (restoreAttempts >= MAX_RESTORE_ATTEMPTS) {
				settleRestoreFallback(latestTotal);
				return;
			}
			const retryDelay = restoreAttempts < 6 ? 120 : 250;
			restoreInitialPage(scroll, latestTotal, retryDelay);
		};

		const timer = setTimeout(() => {
			if (destroyed || restoredInitialPage) return;
			restoreAttempts += 1;
			if (!layoutReadySeen) {
				retryRestore();
				return;
			}

			let scopedScroll: ReturnType<ScrollCapability['forDocument']>;
			try {
				scopedScroll = scroll.forDocument(documentId);
				const resolvedTotal = scopedScroll.getTotalPages() || totalPages;
				const clampedTarget = pageToRestore(targetPage, resolvedTotal);
				scopedScroll.scrollToPage({
					pageNumber: clampedTarget,
					behavior: 'auto',
					alignY: 0
				});
			} catch {
				retryRestore();
				return;
			}

			const verifyTimer = setTimeout(() => {
				if (destroyed) return;
				if (reportMeasuredPage(scopedScroll, totalPages)) return;
				retryRestore();
			}, 100);
			restoreTimers.push(verifyTimer);
		}, delay);

		restoreTimers.push(timer);
	}

	async function handleInitialized(registry: PluginRegistry) {
		if (destroyed) return;

		const scroll = registry.getPlugin('scroll')?.provides?.() as ScrollCapability | undefined;
		const zoom = registry.getPlugin('zoom')?.provides?.() as ZoomCapability | undefined;
		const search = registry.getPlugin('search')?.provides?.() as SearchCapability | undefined;
		const thumbnail = registry.getPlugin('thumbnail')?.provides?.() as any;
		const bookmark = registry.getPlugin('bookmark')?.provides?.() as BookmarkCapability | undefined;
		const documentManager = registry.getPlugin('document-manager')?.provides?.() as DocumentManagerCapability | undefined;

		embedPdfScroll = scroll ?? null;
		embedPdfZoomScope = zoom?.forDocument?.(documentId) ?? null;
		embedPdfSearchScope = search?.forDocument?.(documentId) ?? null;
		embedPdfThumbnailScope = thumbnail?.forDocument?.(documentId) ?? null;
		embedPdfBookmarkCapability = bookmark ?? null;

		unsubscribeDocError?.();
		unsubscribeDocError = documentManager?.onDocumentError?.((event) => {
			if (event.documentId === documentId) {
				const msg = event.message || 'Failed to load PDF document';
				initError = msg;
				onError?.(msg);
			}
		}) ?? null;

		if (embedPdfZoomScope) {
			const updateScale = () => {
				const z = embedPdfZoomScope?.getState?.()?.currentZoomLevel;
				if (typeof z === 'number' && Number.isFinite(z) && z > 0) {
					currentScale = z;
				}
			};
			updateScale();
			unsubscribeZoom?.();
			unsubscribeZoom = embedPdfZoomScope.onStateChange(() => updateScale());
		}

		if (embedPdfSearchScope) {
			unsubscribeSearchState?.();
			unsubscribeSearchState = embedPdfSearchScope.onStateChange((st) => {
				searchLoading = !!st.loading;
				if (Array.isArray(st.results)) {
					searchResults = st.results;
				}
				if (typeof st.activeResultIndex === 'number') {
					activeSearchIndex = st.activeResultIndex;
				}
			});
		}

		if (scroll) {
			const scopedScroll = scroll.forDocument(documentId);
			unsubscribeScroll?.();
			unsubscribeScroll = scopedScroll.onScroll(() => {
				reportMeasuredPage(scopedScroll, scopedScroll.getTotalPages());
			});

			unsubscribeLayoutReady?.();
			unsubscribeLayoutReady = scroll.onLayoutReady((event) => {
				if (event.isInitial) {
					layoutReadySeen = true;
					restoreInitialPage(scroll, event.totalPages);
				}
			});

			registry.pluginsReady().then(() => {
				if (destroyed) return;
				const activeDocument = documentManager?.getActiveDocument?.();
				const timer = setTimeout(() => {
					if (destroyed) return;
					layoutReadySeen = true;
					restoreInitialPage(scroll, activeDocument?.pageCount);
				}, 800);
				restoreTimers.push(timer);
			});
		}

		onReady?.(registry);
		void loadBookmarksIfNeeded();
	}

	$effect(() => {
		if (pdfEngine.error) {
			const msg = pdfEngine.error.message || 'Failed to initialize PDF engine';
			initError = msg;
			onError?.(msg);
		}
	});

	$effect(() => {
		embedPdfCurrentPage = initialPage;
	});

	$effect(() => {
		if (leftPanel === 'search') {
			void tick().then(() => {
				searchInputEl?.focus();
				searchInputEl?.select();
			});
		} else if (leftPanel === 'thumbnails') {
			scheduleThumbnailSidebarJump();
		} else if (leftPanel === 'outline') {
			void loadBookmarksIfNeeded();
		}
	});

	$effect(() => {
		if (typeof window === 'undefined') return;
		window.addEventListener('keydown', handleSearchShortcutKeydown, { capture: true });
		return () => {
			window.removeEventListener('keydown', handleSearchShortcutKeydown, { capture: true });
		};
	});

	$effect(() => {
		const el = embedPdfContainerEl;
		if (!el) return;
		el.addEventListener('wheel', handleEmbedPdfWheelZoom, { capture: true, passive: false });
		return () => {
			el.removeEventListener('wheel', handleEmbedPdfWheelZoom, { capture: true });
		};
	});

	onDestroy(() => {
		destroyed = true;
		unsubscribeScroll?.();
		unsubscribeLayoutReady?.();
		unsubscribeZoom?.();
		unsubscribeSearchState?.();
		unsubscribeDocError?.();
		clearRestoreTimers();
		clearThumbnailJumpTimers();
	});
</script>

{#if initError}
	<div class="embedpdf-error" {style}>
		<p>Failed to initialize PDF viewer</p>
		<p class="error-detail">{initError}</p>
	</div>
{:else if !src}
	<div class="embedpdf-no-source" {style}>
		<p>No PDF source provided</p>
	</div>
{:else if pdfEngine.engine}
	<div
		class="embedpdf-container"
		data-view-mode={viewMode}
		role="region"
		aria-label="PDF document viewer"
		bind:this={embedPdfContainerEl}
		onpointerdown={handlePointerDown}
		onpointerup={handlePointerUp}
		{style}
	>
		<EmbedPDF engine={pdfEngine.engine} {plugins} onInitialized={handleInitialized}>
			{#snippet children({ pluginsReady })}
				{#if pluginsReady}
					<DocumentContent {documentId}>
						{#snippet children({ isLoaded, isError })}
							{#if isError}
								<div class="embedpdf-error">
									<p>Unable to open this PDF document.</p>
								</div>
							{:else if isLoaded}
								<GlobalPointerProvider {documentId} class="pdf-pointer-root">
									<Viewport {documentId} class="pdf-viewport" onscroll={handleViewportScroll}>
										<Scroller {documentId}>
											{#snippet renderPage(page)}
												<Rotate {documentId} pageIndex={page.pageIndex}>
													<PagePointerProvider {documentId} pageIndex={page.pageIndex}>
														<div
															class="pdf-page-surface"
															style="width: {page.width}px; height: {page.height}px;"
														>
															<RenderLayer
																{documentId}
																pageIndex={page.pageIndex}
																scale={baseRenderScale}
																style="pointer-events: none; width: 100%; height: 100%; display: block;"
															/>
															{#if useTilingOverlay}
																<TilingLayer
																	{documentId}
																	pageIndex={page.pageIndex}
																	style="pointer-events: none;"
																/>
															{/if}
															<SearchLayer {documentId} pageIndex={page.pageIndex} />
															<SelectionLayer {documentId} pageIndex={page.pageIndex} />
														</div>
													</PagePointerProvider>
												</Rotate>
											{/snippet}
										</Scroller>
									</Viewport>
								</GlobalPointerProvider>

								{#if leftPanel !== 'none'}
									<aside
										class="pdf-left-sidebar"
										aria-label="PDF navigation"
									>
										<ReaderTabs
											tabs={leftSidebarTabs}
											value={leftPanel}
											idPrefix="pdf-left"
											label="PDF navigation tabs"
											onchange={(id) => onLeftPanelChange?.(id as PdfLeftPanel)}
										/>

										{#if leftPanel === 'thumbnails'}
											<div class="pdf-sidebar-body" id="pdf-left-panel-thumbnails" role="tabpanel" aria-labelledby="pdf-left-tab-thumbnails">
												<ThumbnailsPane {documentId} class="pdf-thumbnails-pane">
													{#snippet children(meta)}
														<button
															type="button"
															class="pdf-thumb-item"
															class:active={embedPdfCurrentPage === meta.pageIndex + 1}
															style="position: absolute; top: {meta.top}px; left: 50%; transform: translateX(-50%); width: {meta.width}px; height: {meta.wrapperHeight}px;"
															onclick={() => jumpToPage(meta.pageIndex + 1)}
														>
															<div
																class="pdf-thumb-frame"
																style="width: {meta.width}px; height: {meta.height}px;"
															>
																<ThumbImg
																	{documentId}
																	{meta}
																	class="pdf-thumb-img"
																/>
															</div>
															<span class="pdf-thumb-label">{meta.pageIndex + 1}</span>
														</button>
													{/snippet}
												</ThumbnailsPane>
											</div>
										{:else if leftPanel === 'outline'}
											<div class="pdf-sidebar-body" id="pdf-left-panel-outline" role="tabpanel" aria-labelledby="pdf-left-tab-outline">
												<div class="pdf-outline-list">
													{#if bookmarksLoading}
														<p class="pdf-sidebar-empty">Loading table of contents…</p>
													{:else if bookmarks.length === 0}
														<p class="pdf-sidebar-empty">No table of contents in this PDF.</p>
													{:else}
														{#each bookmarks as item (item.id)}
															<button
																type="button"
																class="pdf-outline-item"
																class:active={item.pageNumber === embedPdfCurrentPage}
																style="padding-left: {12 + Math.min(item.depth, 5) * 14}px;"
																disabled={item.pageNumber === null}
																onclick={() => {
																	if (item.pageNumber !== null) jumpToPage(item.pageNumber);
																}}
															>
																<span class="pdf-outline-title">{item.title}</span>
																{#if item.pageNumber !== null}
																	<span class="pdf-outline-page">{item.pageNumber}</span>
																{/if}
															</button>
														{/each}
													{/if}
												</div>
											</div>
										{:else if leftPanel === 'search'}
											<div class="pdf-search-panel" id="pdf-left-panel-search" role="tabpanel" aria-labelledby="pdf-left-tab-search">
												<div class="pdf-search-header">
													<div class="pdf-search-input-row">
														<input
															bind:this={searchInputEl}
															type="search"
															bind:value={searchQuery}
															placeholder="Search in PDF…"
															class="pdf-search-input"
															onkeydown={handleSearchKeydown}
														/>
														<button
															type="button"
															class="pdf-search-go"
															onclick={() => runSearch(true)}
															disabled={!searchQuery.trim() || searchLoading}
														>
															{searchLoading ? '…' : 'Find'}
														</button>
													</div>
													<div class="pdf-search-controls">
														<label class="pdf-search-option">
															<input
																type="checkbox"
																bind:checked={searchMatchCase}
																onchange={() => {
																	if (searchQuery.trim()) runSearch(true);
																}}
															/>
															<span>Case</span>
														</label>
														<label class="pdf-search-option">
															<input
																type="checkbox"
																bind:checked={searchWholeWord}
																onchange={() => {
																	if (searchQuery.trim()) runSearch(true);
																}}
															/>
															<span>Word</span>
														</label>
														<div class="pdf-search-nav">
															{#if searchResults.length > 0}
																<span class="pdf-search-count">
																	{activeSearchIndex + 1} / {searchResults.length}
																</span>
															{/if}
															<button
																type="button"
																class="pdf-search-step"
																onclick={prevSearchResult}
																disabled={searchResults.length === 0}
																aria-label="Previous match"
																title="Previous match (Shift+Enter)"
															>
																↑
															</button>
															<button
																type="button"
																class="pdf-search-step"
																onclick={nextSearchResult}
																disabled={searchResults.length === 0}
																aria-label="Next match"
																title="Next match (Enter)"
															>
																↓
															</button>
															{#if searchQuery}
																<button
																	type="button"
																	class="pdf-search-step"
																	onclick={clearSearch}
																	aria-label="Clear search"
																	title="Clear search"
																>
																	✕
																</button>
															{/if}
														</div>
													</div>
												</div>
												<div class="pdf-sidebar-body pdf-search-results">
													{#if searchLoading}
														<p class="pdf-sidebar-empty">Searching…</p>
													{:else if lastExecutedSearch && searchResults.length === 0}
														<p class="pdf-sidebar-empty">No matches found.</p>
													{:else if searchResults.length === 0}
														<p class="pdf-sidebar-empty">Enter text and press Enter to search.</p>
													{:else}
														{#each searchResults as result, idx (`${result.pageIndex}-${result.charIndex}-${idx}`)}
															<button
																type="button"
																class="pdf-search-hit"
																class:active={idx === activeSearchIndex}
																onclick={() => goToSearchResult(idx)}
															>
																<span class="pdf-search-hit-page">Page {result.pageIndex + 1}</span>
																<span class="pdf-search-hit-text">
																	{result.context.truncatedLeft ? '…' : ''}{result.context.before}<mark>{result.context.match}</mark>{result.context.after}{result.context.truncatedRight ? '…' : ''}
																</span>
															</button>
														{/each}
													{/if}
												</div>
											</div>
										{:else if leftPanel === 'bookmarks'}
											<div class="pdf-bookmarks-panel" id="pdf-left-panel-bookmarks" role="tabpanel" aria-labelledby="pdf-left-tab-bookmarks">
												<div class="pdf-bookmarks-header">
													<button
														type="button"
														class="pdf-bookmark-add-btn"
														class:is-bookmarked={currentPageBookmarked}
														disabled={bookmarkSaving}
														onclick={() => onToggleBookmark?.()}
													>
														<svg class="pdf-bookmark-btn-icon" viewBox="0 0 24 24" fill={currentPageBookmarked ? 'currentColor' : 'none'} stroke="currentColor" stroke-width="2" aria-hidden="true">
															<path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2Z"></path>
														</svg>
														{currentPageBookmarked ? `Remove bookmark (p. ${embedPdfCurrentPage})` : `Add bookmark (p. ${embedPdfCurrentPage})`}
													</button>
												</div>
												<div class="pdf-sidebar-body pdf-bookmarks-list">
													{#if sortedUserBookmarks.length === 0}
														<p class="pdf-sidebar-empty">No bookmarks yet. Click above or tap the bookmark ribbon to save this page.</p>
													{:else}
														{#each sortedUserBookmarks as bm (bm.id)}
															<div class="pdf-bookmark-row" class:active={bm.pageNumber === embedPdfCurrentPage}>
																<button
																	type="button"
																	class="pdf-bookmark-jump"
																	onclick={() => jumpToPage(bm.pageNumber)}
																>
																	<span class="pdf-bookmark-label">{bm.label || `Page ${bm.pageNumber}`}</span>
																	<span class="pdf-bookmark-page">p. {bm.pageNumber}</span>
																</button>
																<button
																	type="button"
																	class="pdf-bookmark-remove"
																	aria-label={`Delete bookmark on page ${bm.pageNumber}`}
																	title="Remove bookmark"
																	onclick={() => onDeleteBookmark?.(bm.id)}
																>
																	×
																</button>
															</div>
														{/each}
													{/if}
												</div>
											</div>
										{/if}
									</aside>
								{/if}
							{/if}
						{/snippet}
					</DocumentContent>
				{/if}
			{/snippet}
		</EmbedPDF>
	</div>
{:else}
	<div class="embedpdf-loading" {style}></div>
{/if}

<style>
	.embedpdf-container {
		position: relative;
		width: 100%;
		height: 100%;
		overflow: hidden;
		background-color: #23262b;
	}

	.embedpdf-container[data-view-mode='light'] {
		background-color: #e5e7eb;
	}

	.embedpdf-container[data-view-mode='dark'] {
		background-color: #23262b;
	}

	.embedpdf-container[data-view-mode='inverted'] {
		background-color: #0d0f12;
	}

	.embedpdf-container[data-view-mode='sepia'] {
		background-color: #e8dec8;
	}

	.embedpdf-container :global(.pdf-pointer-root) {
		position: relative;
		width: 100%;
		height: 100%;
	}

	.embedpdf-container :global(.pdf-viewport) {
		width: 100%;
		height: 100%;
		overflow: auto;
		scrollbar-width: none;
		background-color: #23262b;
	}

	.embedpdf-container :global(.pdf-viewport::-webkit-scrollbar) {
		display: none;
	}

	.embedpdf-container[data-view-mode='light'] :global(.pdf-viewport) {
		background-color: #e5e7eb;
	}

	.embedpdf-container[data-view-mode='dark'] :global(.pdf-viewport) {
		background-color: #23262b;
	}

	.embedpdf-container[data-view-mode='inverted'] :global(.pdf-viewport) {
		background-color: #0d0f12;
	}

	.embedpdf-container[data-view-mode='sepia'] :global(.pdf-viewport) {
		background-color: #e8dec8;
	}

	.pdf-page-surface {
		position: relative;
		background-color: #ffffff;
		box-shadow: 0 2px 12px rgba(0, 0, 0, 0.3);
		overflow: hidden;
	}

	.embedpdf-container[data-view-mode='light'] .pdf-page-surface {
		background-color: #ffffff;
		box-shadow: 0 2px 10px rgba(0, 0, 0, 0.14);
	}

	.embedpdf-container[data-view-mode='sepia'] .pdf-page-surface {
		background-color: #ffffff;
		box-shadow: 0 2px 10px rgba(74, 57, 36, 0.18);
	}

	.embedpdf-container[data-view-mode='inverted'] .pdf-page-surface {
		background-color: #0d0f12;
		box-shadow: 0 2px 12px rgba(0, 0, 0, 0.55);
	}

	.embedpdf-container[data-view-mode='inverted'] .pdf-page-surface :global(img),
	.embedpdf-container[data-view-mode='inverted'] .pdf-page-surface :global(canvas) {
		filter: invert(0.92) hue-rotate(180deg) contrast(1.04);
	}

	.embedpdf-container[data-view-mode='light'] .pdf-page-surface :global(img),
	.embedpdf-container[data-view-mode='light'] .pdf-page-surface :global(canvas),
	.embedpdf-container[data-view-mode='dark'] .pdf-page-surface :global(img),
	.embedpdf-container[data-view-mode='dark'] .pdf-page-surface :global(canvas),
	.embedpdf-container[data-view-mode='sepia'] .pdf-page-surface :global(img),
	.embedpdf-container[data-view-mode='sepia'] .pdf-page-surface :global(canvas) {
		filter: none;
	}

	/* Unified Left Overlay Sidebar (Thumbnails / Outline / Search / Bookmarks) */
	.pdf-left-sidebar {
		position: absolute;
		left: 0;
		top: var(--reader-top-bar-height, 52px);
		bottom: 0;
		width: 280px;
		max-width: min(300px, 85vw);
		display: flex;
		flex-direction: column;
		min-height: 0;
		overflow: hidden;
		background: var(--color-surface-base, #0f172a);
		border-right: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		box-shadow: 12px 0 40px rgb(0 0 0 / 0.28);
		z-index: 60;
	}

	.pdf-search-panel,
	.pdf-bookmarks-panel {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
	}

	.pdf-sidebar-body {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	.pdf-left-sidebar :global(.pdf-thumbnails-pane) {
		width: 100%;
		height: 100%;
		padding: 12px 0;
		box-sizing: border-box;
	}

	.pdf-thumb-item {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 4px;
		padding: 0;
		border: none;
		background: transparent;
		cursor: pointer;
		color: var(--color-surface-text-muted, #94a3b8);
	}

	.pdf-thumb-frame {
		border-radius: 6px;
		overflow: hidden;
		border: 2px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		transition: border-color 0.15s;
	}

	.pdf-thumb-item:hover .pdf-thumb-frame {
		border-color: var(--color-primary-400, #fb923c);
	}

	.pdf-thumb-item.active .pdf-thumb-frame {
		border-color: var(--color-primary-500, #f97316);
		box-shadow: 0 0 0 1px var(--color-primary-500, #f97316);
	}

	.pdf-thumb-item.active .pdf-thumb-label {
		color: var(--color-primary-300, #fdba74);
		font-weight: 600;
	}

	.pdf-thumb-frame :global(.pdf-thumb-img) {
		width: 100%;
		height: 100%;
		object-fit: contain;
		display: block;
	}

	.embedpdf-container[data-view-mode='inverted'] .pdf-thumb-frame :global(.pdf-thumb-img) {
		filter: invert(0.92) hue-rotate(180deg) contrast(1.04);
	}

	.pdf-thumb-label {
		font-size: 11px;
		line-height: 16px;
		font-variant-numeric: tabular-nums;
	}

	.pdf-outline-list {
		display: flex;
		flex-direction: column;
		padding: 8px;
		gap: 2px;
	}

	.pdf-outline-item {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		width: 100%;
		padding: 8px 10px;
		border: none;
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		text-align: left;
		cursor: pointer;
		transition: background-color 0.15s, color 0.15s;
	}

	.pdf-outline-item:hover:not(:disabled) {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.pdf-outline-item.active {
		background: color-mix(in srgb, var(--color-primary-500) 14%, var(--color-surface-overlay));
		color: var(--color-primary-300);
	}

	.pdf-outline-item:disabled {
		opacity: 0.55;
		cursor: default;
	}

	.pdf-outline-title {
		min-width: 0;
		flex: 1;
		overflow: hidden;
		text-overflow: ellipsis;
		display: -webkit-box;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
	}

	.pdf-outline-page {
		flex-shrink: 0;
		font-size: 11px;
		font-variant-numeric: tabular-nums;
		color: var(--color-surface-text-muted, #94a3b8);
	}

	.pdf-search-header {
		padding: 12px;
		border-bottom: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.pdf-search-input-row {
		display: flex;
		gap: 6px;
	}

	.pdf-search-input {
		flex: 1;
		min-width: 0;
		height: 36px;
		padding: 0 10px;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
	}

	.pdf-search-input:focus {
		outline: none;
		border-color: var(--color-primary-500, #f97316);
	}

	.pdf-search-go {
		height: 36px;
		padding: 0 12px;
		border: 1px solid color-mix(in srgb, var(--color-primary-500) 55%, transparent);
		border-radius: 6px;
		background: color-mix(in srgb, var(--color-primary-500) 12%, var(--color-surface-overlay));
		color: var(--color-primary-300);
		font-size: 13px;
		font-weight: 500;
		cursor: pointer;
	}

	.pdf-search-go:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 70%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 18%, var(--color-surface-overlay));
	}

	.pdf-search-go:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}

	.pdf-search-controls {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		font-size: 12px;
		color: var(--color-surface-text-muted, #94a3b8);
	}

	.pdf-search-option {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		cursor: pointer;
		user-select: none;
	}

	.pdf-search-nav {
		display: flex;
		align-items: center;
		gap: 4px;
		margin-left: auto;
	}

	.pdf-search-count {
		font-variant-numeric: tabular-nums;
		margin-right: 4px;
	}

	.pdf-search-step {
		width: 28px;
		height: 28px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		border: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
		border-radius: 6px;
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
		color: var(--color-surface-text, #e2e8f0);
		cursor: pointer;
		font-size: 12px;
	}

	.pdf-search-step:hover:not(:disabled) {
		border-color: color-mix(in srgb, var(--color-primary-400) 70%, transparent);
		color: var(--color-primary-300);
	}

	.pdf-search-step:disabled {
		opacity: 0.35;
		cursor: not-allowed;
	}

	.pdf-search-results {
		padding: 8px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.pdf-search-hit {
		display: flex;
		flex-direction: column;
		gap: 3px;
		width: 100%;
		padding: 8px 10px;
		border: 1px solid transparent;
		border-radius: 6px;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		text-align: left;
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s;
	}

	.pdf-search-hit:hover {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.pdf-search-hit.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 55%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 12%, var(--color-surface-overlay));
	}

	.pdf-search-hit-page {
		font-size: 11px;
		font-weight: 600;
		color: var(--color-primary-300, #fdba74);
	}

	.pdf-search-hit-text {
		font-size: 12px;
		line-height: 1.4;
		color: var(--color-surface-text-muted, #94a3b8);
		word-break: break-word;
	}

	.pdf-search-hit-text mark {
		background: color-mix(in srgb, var(--color-primary-500) 30%, transparent);
		color: var(--color-surface-text, #e2e8f0);
		border-radius: 2px;
		padding: 0 2px;
	}

	.pdf-bookmarks-header {
		padding: 12px;
		border-bottom: 1px solid var(--color-surface-border, rgba(55, 65, 81, 0.6));
	}

	.pdf-bookmark-add-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		width: 100%;
		padding: 9px 12px;
		border: 1px solid color-mix(in srgb, var(--color-primary-500) 55%, transparent);
		border-radius: 7px;
		background: color-mix(in srgb, var(--color-primary-500) 14%, var(--color-surface-overlay));
		color: var(--color-primary-300);
		font-size: 13px;
		font-weight: 500;
		cursor: pointer;
		transition: background-color 0.15s, border-color 0.15s, color 0.15s;
	}

	.pdf-bookmark-add-btn:hover:not(:disabled) {
		background: color-mix(in srgb, var(--color-primary-500) 22%, var(--color-surface-overlay));
		border-color: color-mix(in srgb, var(--color-primary-400) 75%, transparent);
	}

	.pdf-bookmark-add-btn.is-bookmarked {
		border-color: rgba(239, 68, 68, 0.45);
		background: rgba(239, 68, 68, 0.14);
		color: #fca5a5;
	}

	.pdf-bookmark-add-btn.is-bookmarked:hover:not(:disabled) {
		background: rgba(239, 68, 68, 0.22);
		border-color: rgba(239, 68, 68, 0.65);
	}

	.pdf-bookmark-add-btn:disabled {
		opacity: 0.5;
		cursor: wait;
	}

	.pdf-bookmark-btn-icon {
		width: 15px;
		height: 15px;
		flex-shrink: 0;
	}

	.pdf-bookmarks-list {
		padding: 8px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.pdf-bookmark-row {
		display: flex;
		align-items: center;
		gap: 4px;
		border-radius: 6px;
		border: 1px solid transparent;
		transition: background-color 0.15s, border-color 0.15s;
	}

	.pdf-bookmark-row:hover {
		background: var(--color-surface-overlay, rgba(15, 23, 42, 0.85));
	}

	.pdf-bookmark-row.active {
		border-color: color-mix(in srgb, var(--color-primary-500) 50%, transparent);
		background: color-mix(in srgb, var(--color-primary-500) 14%, var(--color-surface-overlay));
	}

	.pdf-bookmark-jump {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		flex: 1;
		min-width: 0;
		padding: 8px 6px 8px 10px;
		border: none;
		background: transparent;
		color: var(--color-surface-text, #e2e8f0);
		font-size: 13px;
		text-align: left;
		cursor: pointer;
	}

	.pdf-bookmark-label {
		min-width: 0;
		flex: 1;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.pdf-bookmark-page {
		flex-shrink: 0;
		font-size: 12px;
		font-variant-numeric: tabular-nums;
		color: var(--color-primary-300, #fdba74);
	}

	.pdf-bookmark-remove {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		margin-right: 4px;
		border: none;
		border-radius: 5px;
		background: transparent;
		color: var(--color-surface-text-muted, #94a3b8);
		font-size: 16px;
		line-height: 1;
		cursor: pointer;
	}

	.pdf-bookmark-remove:hover {
		background: rgba(239, 68, 68, 0.16);
		color: #f87171;
	}

	.pdf-sidebar-empty {
		padding: 20px 14px;
		text-align: center;
		font-size: 13px;
		color: var(--color-surface-text-muted, #94a3b8);
		margin: 0;
	}

	.embedpdf-error,
	.embedpdf-no-source,
	.embedpdf-loading {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		height: 100%;
		width: 100%;
		color: var(--color-surface-text-muted, #94a3b8);
		padding: 20px;
		text-align: center;
	}

	.embedpdf-error {
		color: var(--color-surface-text, #e2e8f0);
	}

	.embedpdf-error p {
		margin: 0 0 8px;
	}

	.error-detail {
		font-size: 12px;
		color: var(--color-surface-text-muted, #94a3b8);
	}
</style>
