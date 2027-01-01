<script lang="ts">
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
	import { onDestroy, onMount, tick } from 'svelte';
	import { afterNavigate, replaceState } from '$app/navigation';
	import { readerSettings } from '$lib/stores/readerSettings';
	import { appActivity } from '$lib/stores';
	import AppearancePanel from './AppearancePanel.svelte';
	import ReaderPanel from './ReaderPanel.svelte';
	import SystemPanel from './SystemPanel.svelte';
	import JobsPanel from './JobsPanel.svelte';
	import OpdsPanel from './OpdsPanel.svelte';
	import RemovedBooksPanel from './RemovedBooksPanel.svelte';
	import LibraryModal from '$lib/components/LibraryModal.svelte';
	import { confirmBulkAction } from '$lib/utils/bulk-confirm';
	import { DEFAULT_AUDIO_LIBRARY_ICON, DEFAULT_LIBRARY_ICON, parseLibraryIcon } from '$lib/utils/library-icons';

	let settings = $state<any>({
		libraries: [],
		metadata: {
			providers: [],
			auto_fetch_on_import: false
		}
	});
	let loading = $state(true);
	let scanning = $state(false);
	let deletingLibraryId = $state<number | null>(null);
	let globalMetadataProtectionSaving = $state(false);
	let globalMetadataProtectionMessage = $state('');
	let globalMetadataProtectionCheckbox: HTMLInputElement | null = $state(null);
	let scanPollTimer: number | null = null;
	let activeLibraryScanJobs = $state<any[]>([]);
	let activeTab = $state<'general' | 'reader' | 'appearance' | 'opds' | 'jobs' | 'system'>('general');
	let settingsTabContainer: HTMLDivElement | null = $state(null);
	let settingsTabIndicatorStyle = $state('opacity: 0; transform: translateX(0); width: 0;');

	const globalComicSpreadFallbackOptions = [
		{ id: 'right', name: 'Right side' },
		{ id: 'left', name: 'Left side' },
		{ id: 'disabled', name: 'Disabled' }
	];
	let bookCoverSettings = $state({
		preserve_full_cover: true,
		vertical_cropping: true,
		horizontal_cropping: true,
		aspect_ratio_threshold: 2.5,
		smart_cropping: true,
		comic_spread_fallback: 'right'
	});
	let savedBookCoverSettingsSnapshot = $state('');
	let coverSettingsDirty = $derived(
		savedBookCoverSettingsSnapshot !== '' && JSON.stringify(bookCoverSettings) !== savedBookCoverSettingsSnapshot
	);
	let coverSettingsSaved = $state(false);
	let coverSettingsSaving = $state(false);
	let coverRegenerating = $state(false);
	let coverActionMessage = $state('');
	let settingsMainEl: HTMLElement | null = null;
	let previousMainOverscrollBehaviorY = '';

	let showLibraryModal = $state(false);
	let editingLibrary = $state<any>(null);
	let anyLibraryScanning = $derived(
		!!settings.libraries?.some((library: any) => library.is_importing)
	);
	let scanActive = $derived(scanning || anyLibraryScanning || activeLibraryScanJobs.length > 0);
	let protectedLibraryCount = $derived(
		settings.libraries?.filter((library: any) => library.metadata_protection_enabled).length || 0
	);
	let allLibrariesProtected = $derived(
		(settings.libraries?.length || 0) > 0 && protectedLibraryCount === settings.libraries.length
	);
	let libraryProtectionIsMixed = $derived(
		protectedLibraryCount > 0 && protectedLibraryCount < (settings.libraries?.length || 0)
	);

	async function openLibraryModal(library: any = null) {
		editingLibrary = null;
		if (library?.id) {
			try {
				const response = await fetch(`/api/libraries/${library.id}`, { cache: 'no-store' });
				editingLibrary = response.ok ? await response.json() : library;
			} catch (e) {
				console.error('Failed to load library for editing:', e);
				editingLibrary = library;
			}
		}
		showLibraryModal = true;
	}

	function closeLibraryModal() {
		showLibraryModal = false;
		editingLibrary = null;
	}

	async function handleLibrarySaved(result: { library: any; isEditing: boolean; foldersChanged: boolean; scopeChanged: boolean }) {
		closeLibraryModal();
		await loadSettings();
		if ((window as any).refreshSidebar) {
			(window as any).refreshSidebar();
		}
		if (result.isEditing && (result.foldersChanged || result.scopeChanged)) {
			const scanTarget = { ...result.library, id: Number(result.library.id) };
			if (isLibraryScanActive(scanTarget)) {
				setActiveTab('jobs');
			} else if (confirm('Library folders or content type changed. Scan this library now?')) {
				await scanLibrary(scanTarget);
			}
		}
	}

	function handleLibraryMetadataProtectionChanged(library: any, enabled: boolean) {
		settings = {
			...settings,
			libraries: (settings.libraries || []).map((item: any) =>
				item.id === library.id ? { ...item, metadata_protection_enabled: enabled } : item
			)
		};
		if (editingLibrary?.id === library.id) {
			editingLibrary = { ...editingLibrary, metadata_protection_enabled: enabled };
		}
	}

	async function updateAllLibraryMetadataProtection(event: Event) {
		const checkbox = event.currentTarget as HTMLInputElement;
		const enabled = checkbox.checked;
		if (!enabled && !confirm('Allow automatic metadata updates in every library? Fields changed by users will remain individually protected.')) {
			checkbox.checked = allLibrariesProtected;
			checkbox.indeterminate = libraryProtectionIsMixed;
			return;
		}

		const previousLibraries = settings.libraries || [];
		settings = {
			...settings,
			libraries: previousLibraries.map((library: any) => ({
				...library,
				metadata_protection_enabled: enabled
			}))
		};
		globalMetadataProtectionSaving = true;
		globalMetadataProtectionMessage = '';
		try {
			const response = await fetch('/api/libraries/metadata-protection', {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ enabled })
			});
			if (!response.ok) {
				globalMetadataProtectionMessage = await response.text();
				settings = { ...settings, libraries: previousLibraries };
				return;
			}
			globalMetadataProtectionMessage = enabled
				? 'Existing metadata is protected in every library.'
				: 'Library-wide protection is off; user-edited fields remain protected.';
		} catch (error) {
			console.error('Failed to update metadata protection for all libraries:', error);
			globalMetadataProtectionMessage = 'Unable to update metadata protection.';
			settings = { ...settings, libraries: previousLibraries };
		} finally {
			globalMetadataProtectionSaving = false;
		}
	}

	function updateBookCoverSetting(key: string, value: any) {
		bookCoverSettings = { ...bookCoverSettings, [key]: value };
	}

	async function saveBookCoverSettings() {
		coverSettingsSaving = true;
		coverActionMessage = '';
		try {
			const response = await fetch('/api/settings/book-covers', {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(bookCoverSettings)
			});
			if (response.ok) {
				const data = await response.json();
				bookCoverSettings = data;
				savedBookCoverSettingsSnapshot = JSON.stringify(data);
				settings = { ...settings, book_covers: data };
				coverSettingsSaved = true;
				setTimeout(() => (coverSettingsSaved = false), 2000);
			}
		} catch (e) {
			console.error('Failed to save book cover settings:', e);
		} finally {
			coverSettingsSaving = false;
		}
	}

	async function regenerateBookCovers(mode: 'all' | 'missing') {
		if (mode === 'all' && !confirm('Regenerate covers for all books across every library? This may take a while.')) {
			return;
		}
		coverRegenerating = true;
		coverActionMessage = '';
		const pendingJob = appActivity.startPendingJob({
			job_type: 'cover_regenerate',
			title: mode === 'all' ? 'Regenerate book covers' : 'Regenerate missing book covers',
			payload: { mode }
		});
		try {
			const response = await fetch('/api/settings/book-covers/regenerate', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ mode })
			});
			if (response.ok) {
				const job = await response.json().catch(() => null);
				if (job?.id) {
					appActivity.confirmPendingJob(pendingJob, job);
				} else {
					appActivity.confirmPendingJob(pendingJob);
				}
				await appActivity.refresh();
				coverActionMessage = mode === 'all'
					? 'Cover regeneration job queued for all books.'
					: 'Cover regeneration job queued for books missing covers.';
			} else {
				appActivity.failPendingJob(pendingJob, 'Unable to queue cover regeneration.');
			}
		} catch (e) {
			console.error('Failed to start cover regeneration:', e);
			appActivity.failPendingJob(pendingJob, 'Unable to queue cover regeneration.');
		} finally {
			coverRegenerating = false;
			setTimeout(() => (coverActionMessage = ''), 4000);
		}
	}

	async function regenerateLibraryCovers(library: any, mode: 'all' | 'missing') {
		if (!library?.id) return;
		if (!confirmBulkAction({
			action: mode === 'all' ? 'regenerate covers for' : 'regenerate missing covers for',
			count: library.book_count || 0
		})) return;

		coverRegenerating = true;
		coverActionMessage = '';
		const pendingJob = appActivity.startPendingJob({
			job_type: 'cover_regenerate',
			title: mode === 'all' ? `Regenerate covers for ${library.name}` : `Regenerate missing covers for ${library.name}`,
			payload: { mode, library_id: library.id, library_name: library.name }
		});
		try {
			const response = await fetch('/api/settings/book-covers/regenerate', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ mode, library_id: library.id })
			});
			if (!response.ok) {
				appActivity.failPendingJob(pendingJob, 'Unable to queue cover regeneration.');
				return;
			}
			const job = await response.json().catch(() => null);
			if (job?.id) {
				appActivity.confirmPendingJob(pendingJob, job);
			} else {
				appActivity.confirmPendingJob(pendingJob);
			}
			await appActivity.refresh();
			coverActionMessage = mode === 'all'
				? `Cover regeneration job queued for ${library.name}.`
				: `Missing cover regeneration job queued for ${library.name}.`;
		} catch (e) {
			console.error('Failed to start library cover regeneration:', e);
			appActivity.failPendingJob(pendingJob, 'Unable to queue cover regeneration.');
		} finally {
			coverRegenerating = false;
			setTimeout(() => (coverActionMessage = ''), 4000);
		}
	}

	async function deleteLibrary(library: any) {
		if (!confirm(`Delete library "${library.name}" and all its books? This cannot be undone.`)) return;

		deletingLibraryId = library.id;
		try {
			const response = await fetch(`/api/libraries/${library.id}`, { method: 'DELETE' });
			if (response.ok) {
				await loadSettings();
				if ((window as any).refreshSidebar) {
					(window as any).refreshSidebar();
				}
			}
		} catch (e) {
			console.error('Failed to delete library:', e);
		} finally {
			deletingLibraryId = null;
		}
	}

	async function loadSettings() {
		try {
			const res = await fetch('/api/settings', { cache: 'no-store' });
			if (!res.ok) {
				throw new Error(`Unable to load settings: ${res.status}`);
			}
			const data = await res.json();
			settings = data;
			bookCoverSettings = {
				preserve_full_cover: data.book_covers?.preserve_full_cover ?? true,
				vertical_cropping: data.book_covers?.vertical_cropping ?? true,
				horizontal_cropping: data.book_covers?.horizontal_cropping ?? true,
				aspect_ratio_threshold: data.book_covers?.aspect_ratio_threshold ?? 2.5,
				smart_cropping: data.book_covers?.smart_cropping ?? true,
				comic_spread_fallback: data.book_covers?.comic_spread_fallback ?? 'right'
			};
			savedBookCoverSettingsSnapshot = JSON.stringify(bookCoverSettings);
			return data;
		} catch (e) {
			console.error('Failed to fetch settings:', e);
			return null;
		}
	}

	function getJobLibraryId(job: any): number | null {
		const payload = job?.payload;
		if (!payload) return null;
		if (typeof payload.library_id === 'number') return payload.library_id;
		if (typeof payload.library_id === 'string') {
			const parsed = Number.parseInt(payload.library_id, 10);
			return Number.isNaN(parsed) ? null : parsed;
		}
		return null;
	}

	function getLibraryScanJob(libraryId: number) {
		return activeLibraryScanJobs.find((job: any) => getJobLibraryId(job) === libraryId);
	}

	function isLibraryScanQueued(library: any): boolean {
		return getLibraryScanJob(library.id)?.status === 'queued';
	}

	function isLibraryScanRunning(library: any): boolean {
		const job = getLibraryScanJob(library.id);
		return library.is_importing || job?.status === 'running';
	}

	function isLibraryScanActive(library: any): boolean {
		return isLibraryScanQueued(library) || isLibraryScanRunning(library);
	}

	async function refreshScanState() {
		const [data, activeJobs] = await Promise.all([loadSettings(), loadActiveLibraryScanJobs()]);
		const libraryScanning = !!data?.libraries?.some((library: any) => library.is_importing);
		scanning = libraryScanning || activeJobs.length > 0;
		if (scanning) {
			startScanPolling();
		} else {
			stopScanPolling();
		}
	}

	async function loadActiveLibraryScanJobs() {
		try {
			const res = await fetch('/api/jobs?status=queued,running,cancelling,pausing,paused&type=library_scan&limit=100&summary=1', { cache: 'no-store' });
			if (!res.ok) {
				activeLibraryScanJobs = [];
				return [];
			}
			const jobs = await res.json();
			activeLibraryScanJobs = jobs;
			return jobs;
		} catch (e) {
			console.error('Failed to load active scan jobs:', e);
			activeLibraryScanJobs = [];
			return [];
		}
	}

	async function scanLibrary(library: any) {
		const pendingJob = appActivity.startPendingJob({
			job_type: 'library_scan',
			title: `Scan library: ${library.name}`,
			payload: { library_id: library.id, library_name: library.name }
		});
		try {
			const response = await fetch(`/api/libraries/${library.id}/scan`, { method: 'POST' });
			if (response.ok) {
				const result = await response.json().catch(() => null);
				if (result?.job_id) {
					appActivity.confirmPendingJob(pendingJob, result.job_id);
				} else {
					appActivity.confirmPendingJob(pendingJob);
				}
				if ((window as any).refreshSidebar) {
					(window as any).refreshSidebar();
				}
				await appActivity.refresh();
				await Promise.all([loadSettings(), loadActiveLibraryScanJobs()]);
				scanning = true;
				startScanPolling();
			} else {
				appActivity.failPendingJob(pendingJob, 'Unable to queue library scan.');
			}
		} catch (e) {
			console.error('Failed to scan library:', e);
			appActivity.failPendingJob(pendingJob, 'Unable to queue library scan.');
		}
	}

	function startScanPolling() {
		if (scanPollTimer !== null) return;
		scanPollTimer = window.setInterval(async () => {
			if ((window as any).refreshSidebar) {
				(window as any).refreshSidebar();
			}
			const [data, activeJobs] = await Promise.all([loadSettings(), loadActiveLibraryScanJobs()]);
			const libraryScanning = !!data?.libraries?.some((library: any) => library.is_importing);
			const stillActive = libraryScanning || activeJobs.length > 0;
			scanning = stillActive;
			if (!stillActive) {
				stopScanPolling();
				await loadSettings();
				if ((window as any).refreshSidebar) {
					(window as any).refreshSidebar();
				}
			}
		}, 3000);
	}

	function stopScanPolling() {
		if (scanPollTimer !== null) {
			window.clearInterval(scanPollTimer);
			scanPollTimer = null;
		}
	}

	async function triggerScan() {
		if (scanActive) {
			setActiveTab('jobs');
			return;
		}
		if (!confirm('Scan all configured libraries? This can take a while and may slow background storage access while it runs.')) {
			return;
		}
		scanning = true;
		const pendingJob = appActivity.startPendingJob({
			job_type: 'library_scan',
			title: 'Scan libraries'
		});
		try {
			const response = await fetch('/api/scan', { method: 'POST' });
			const result = response.ok ? await response.json().catch(() => null) : null;
			if (response.ok) {
				const jobIds = [...(result?.queued_jobs ?? []), ...(result?.existing_jobs ?? [])];
				if (jobIds.length > 0) {
					appActivity.confirmPendingJob(pendingJob, jobIds);
				} else {
					appActivity.removePendingJob(pendingJob);
				}
				await appActivity.refresh();
			} else {
				appActivity.failPendingJob(pendingJob, 'Unable to queue library scan.');
			}
			if ((window as any).refreshSidebar) {
				(window as any).refreshSidebar();
			}
			const [data, activeJobs] = await Promise.all([loadSettings(), loadActiveLibraryScanJobs()]);
			const queued = result?.queued_count ?? 0;
			const existing = result?.existing_count ?? 0;
			const libraryScanning = !!data?.libraries?.some((library: any) => library.is_importing);
			scanning = queued > 0 || existing > 0 || libraryScanning || activeJobs.length > 0;
			if (scanning) {
				startScanPolling();
				if (existing > 0 && queued === 0) {
					setActiveTab('jobs');
				}
			} else {
				stopScanPolling();
			}
		} catch (e) {
			console.error('Scan failed:', e);
			appActivity.failPendingJob(pendingJob, 'Unable to queue library scan.');
			scanning = false;
		}
	}

	function syncSettingsTabFromUrl() {
		const tab = new URLSearchParams(window.location.search).get('tab');
		if (tab === 'users' || tab === 'admin') activeTab = 'system';
		else if (tab === 'activity' || tab === 'jobs') activeTab = 'jobs';
		else if (tab === 'metadata') window.location.replace('/library');
		else if (tab === 'libraries') activeTab = 'general';
		else if (tab === 'general' || tab === 'reader' || tab === 'appearance' || tab === 'opds' || tab === 'system') activeTab = tab;
		else activeTab = 'general';
	}
	afterNavigate(syncSettingsTabFromUrl);

	function setActiveTab(tab: 'general' | 'reader' | 'appearance' | 'opds' | 'jobs' | 'system') {
		activeTab = tab;
		if (typeof window === 'undefined') return;
		const url = new URL(window.location.href);
		if (tab === 'general') {
			url.searchParams.delete('tab');
		} else {
			url.searchParams.set('tab', tab === 'jobs' ? 'activity' : tab);
		}
		replaceState(`${url.pathname}${url.search}${url.hash}`, {});
	}

	async function updateSettingsTabIndicator() {
		await tick();
		const container = settingsTabContainer;
		const activeButton = container?.querySelector('[data-tab-active="true"]') as HTMLElement | null;
		if (!container || !activeButton) {
			settingsTabIndicatorStyle = 'opacity: 0; transform: translateX(0); width: 0;';
			return;
		}
		const containerRect = container.getBoundingClientRect();
		const activeRect = activeButton.getBoundingClientRect();
		settingsTabIndicatorStyle = `opacity: 1; width: ${activeRect.width}px; transform: translateX(${activeRect.left - containerRect.left + container.scrollLeft}px);`;
	}

	$effect(() => {
		activeTab;
		void updateSettingsTabIndicator();
	});

	$effect(() => {
		if (globalMetadataProtectionCheckbox) {
			globalMetadataProtectionCheckbox.indeterminate = libraryProtectionIsMixed;
		}
	});

	onMount(async () => {
		syncSettingsTabFromUrl();
		settingsMainEl = document.querySelector('main');
		if (settingsMainEl) {
			previousMainOverscrollBehaviorY = settingsMainEl.style.overscrollBehaviorY;
			settingsMainEl.style.overscrollBehaviorY = 'contain';
		}

		await Promise.all([loadSettings(), loadActiveLibraryScanJobs()]);
		if (scanActive) {
			startScanPolling();
		}
		(window as any).refreshSettingsScans = refreshScanState;
		void readerSettings.syncWithBackend();
		loading = false;
		void updateSettingsTabIndicator();
		window.addEventListener('resize', updateSettingsTabIndicator);
	});

	onDestroy(() => {
		if (typeof window !== 'undefined') {
			window.removeEventListener('resize', updateSettingsTabIndicator);
		}
		if (settingsMainEl) {
			settingsMainEl.style.overscrollBehaviorY = previousMainOverscrollBehaviorY;
		}
		stopScanPolling();
		if ((window as any).refreshSettingsScans === refreshScanState) {
			delete (window as any).refreshSettingsScans;
		}
	});
</script>

<svelte:head>
	<link rel="stylesheet" href="/fonts/spectral.css" />
</svelte:head>

<div class="flex min-h-full flex-col gap-5 pb-[calc(1rem+env(safe-area-inset-bottom))]">
	<div class="flex items-center justify-between">
		<div>
			<h1 class="text-[1.375rem] font-bold text-[var(--color-surface-text)]">Settings</h1>
			<p class="mt-1 text-[var(--color-surface-text-muted)]">Manage your library and application settings</p>
		</div>
	</div>

	<!-- Tabs -->
	<div bind:this={settingsTabContainer} class="settings-tab-scroll relative flex space-x-1 overflow-x-auto overflow-y-hidden border-b border-[var(--color-surface-border)]" onscroll={updateSettingsTabIndicator}>
		<div class="settings-tab-indicator" style={settingsTabIndicatorStyle}></div>
		<button
			type="button"
			onclick={() => setActiveTab('general')}
			data-tab-active={activeTab === 'general'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'general' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			Libraries
		</button>
		<button
			type="button"
			onclick={() => setActiveTab('appearance')}
			data-tab-active={activeTab === 'appearance'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'appearance' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			Appearance
		</button>
		<button
			type="button"
			onclick={() => setActiveTab('reader')}
			data-tab-active={activeTab === 'reader'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'reader' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			Reader
		</button>
		<button
			type="button"
			onclick={() => setActiveTab('opds')}
			data-tab-active={activeTab === 'opds'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'opds' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			OPDS
		</button>
		<button
			type="button"
			onclick={() => setActiveTab('jobs')}
			data-tab-active={activeTab === 'jobs'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'jobs' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			Activity
		</button>
		<button
			type="button"
			onclick={() => setActiveTab('system')}
			data-tab-active={activeTab === 'system'}
			class="settings-tab-button px-3.5 py-2 text-sm font-medium transition-colors {activeTab === 'system' ? 'text-[var(--color-primary-500)]' : 'text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
		>
			System
		</button>
	</div>

	<div class="flex min-h-[24rem] flex-1 flex-col">
		{#if loading}
			<div class="flex flex-1 items-center justify-center">
				<div class="h-12 w-12 animate-spin rounded-full border-b-2 border-[var(--color-primary-500)]"></div>
			</div>
		{:else if activeTab === 'appearance'}
			<AppearancePanel />
		{:else if activeTab === 'reader'}
			<ReaderPanel />
		{:else if activeTab === 'general'}
			<div class="space-y-6">
				<!-- Libraries -->
				<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
					<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
						<div class="flex items-center space-x-3">
							<div class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
								<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 14v3m4-3v3m4-3v3M3 21h18M3 10h18M3 7l9-4 9 4M4 10h16v11H4V10z"></path>
								</svg>
							</div>
							<div class="min-w-0 space-y-0.5">
								<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Libraries</h2>
								<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">
									Configure library folders and scanning
									<span class="mx-1.5 opacity-50">&middot;</span>
									<a href="/settings?tab=system#scheduled-tasks" onclick={async (event) => { event.preventDefault(); setActiveTab('system'); await tick(); document.getElementById('scheduled-tasks')?.scrollIntoView({ block: 'start' }); }} class="text-[var(--color-primary-400)] hover:text-[var(--color-primary-300)] hover:underline">Automatic scans</a>
								</p>
							</div>
						</div>
						<div class="flex w-full items-center gap-2 sm:w-auto">
							<button
								type="button"
								onclick={triggerScan}
								class="inline-flex h-9 flex-1 items-center justify-center gap-2 whitespace-nowrap rounded-lg border border-[var(--color-surface-border)] px-3 text-sm font-medium text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:cursor-not-allowed disabled:opacity-70 sm:flex-none"
								title={scanActive ? 'View activity' : 'Scan all libraries'}
							>
								<svg class="h-4 w-4 {scanActive ? 'animate-scan-spin text-[var(--color-primary-400)]' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
								</svg>
								<span>{scanActive ? 'View Activity' : 'Scan All'}</span>
							</button>
							<button
								type="button"
								onclick={() => openLibraryModal()}
								class="accent-action inline-flex h-9 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-3.5 text-sm font-medium transition-colors sm:flex-none"
							>
								<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6v6m0 0v6m0-6h6m-6 0H6"></path>
								</svg>
								<span>Add Library</span>
							</button>
						</div>
					</div>
					<label class="flex items-center justify-between gap-4 border-b border-[var(--color-surface-border)] bg-[var(--color-surface-base)]/30 px-5 py-3 transition-colors hover:bg-[var(--color-surface-base)]/50">
						<span class="min-w-0">
							<span class="flex flex-wrap items-center gap-2">
								<span class="text-sm font-medium text-[var(--color-surface-text)]">Protect existing metadata in all libraries</span>
								{#if settings.libraries?.length}
									<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2 py-0.5 text-[11px] font-medium text-[var(--color-primary-400)]">
										{protectedLibraryCount}/{settings.libraries.length} protected
									</span>
								{/if}
							</span>
							<span class="mt-0.5 block max-w-3xl text-xs leading-5 text-[var(--color-surface-text-muted)]">
								Prevent scans, refreshes, provider lookups, and cover regeneration from replacing existing values. User-edited fields stay protected individually when off.
							</span>
						</span>
						<input
							bind:this={globalMetadataProtectionCheckbox}
							type="checkbox"
							checked={allLibrariesProtected}
							disabled={globalMetadataProtectionSaving || !settings.libraries?.length}
							onchange={updateAllLibraryMetadataProtection}
							aria-label="Protect existing metadata in all libraries"
							class="settings-switch"
						/>
					</label>
					{#if globalMetadataProtectionMessage}
						<div class="border-b border-[var(--color-surface-border)] bg-[var(--color-surface-base)]/20 px-5 py-2 text-xs text-[var(--color-surface-text-muted)]">
							{globalMetadataProtectionMessage}
						</div>
					{/if}
					{#if settings.libraries && settings.libraries.length > 0}
						<div class="divide-y divide-[var(--color-surface-border)]">
							{#each settings.libraries as lib (lib.id)}
								{@const parsedIcon = parseLibraryIcon(lib.icon || (lib.media_scope === 'audio' ? DEFAULT_AUDIO_LIBRARY_ICON : DEFAULT_LIBRARY_ICON))}
								{@const cleanPaths = (lib.paths || []).filter((p: string) => p.trim())}
								{@const itemCount = lib.book_count ?? 0}
								{@const hasStatusIcons = Boolean(lib.exclude_from_suggestions || lib.metadata_protection_enabled)}
								<div class="settings-list-row flex flex-col gap-2.5 px-5 py-3.5 sm:flex-row sm:items-center sm:justify-between {isLibraryScanActive(lib) ? 'bg-[var(--color-primary-500)]/5' : ''}">
									<div class="settings-list-row-content flex min-w-0 flex-1 items-center gap-3">
										<div class="flex h-6 w-6 flex-shrink-0 items-center justify-center text-[var(--color-primary-400)]">
											{#if isLibraryScanActive(lib)}
												<svg class="h-5 w-5 animate-scan-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
												</svg>
											{:else if parsedIcon?.svg}
												<div class="settings-library-icon h-5 w-5">
													{@html parsedIcon.svg}
												</div>
											{:else}
												<svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253"></path>
												</svg>
											{/if}
										</div>
										<div class="min-w-0 flex-1">
											<div class="flex flex-wrap items-center gap-1.5">
												<h3 class="truncate text-sm font-semibold text-[var(--color-surface-text)]">{lib.name}</h3>
												<span class="rounded-full bg-[var(--color-surface-base)] px-2 py-0.5 text-[11px] font-medium tabular-nums text-[var(--color-surface-text-muted)]">
													{itemCount.toLocaleString()} {lib.media_scope === 'audio' ? (itemCount === 1 ? 'audio item' : 'audio items') : (itemCount === 1 ? 'book' : 'books')}
												</span>
												{#if isLibraryScanRunning(lib)}
													<span class="passive-status-indicator">Scanning</span>
												{:else if isLibraryScanQueued(lib)}
													<span class="rounded-full bg-[var(--color-surface-base)] px-2 py-0.5 text-[11px] font-semibold text-[var(--color-surface-text-muted)]">Queued</span>
												{/if}
											</div>
											{#if cleanPaths.length > 0}
												<div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-[var(--color-surface-text-muted)]">
													{#each cleanPaths as path}
														<span class="inline-flex min-w-0 max-w-full items-center gap-1">
															<svg class="h-3.5 w-3.5 flex-shrink-0 opacity-70" fill="none" stroke="currentColor" viewBox="0 0 24 24">
																<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"></path>
															</svg>
															<span class="truncate font-mono">{path}</span>
														</span>
													{/each}
												</div>
											{/if}
										</div>
									</div>
									<div class="flex items-center justify-end gap-2 sm:flex-shrink-0">
										{#if hasStatusIcons}
											<div class="flex items-center gap-1.5">
												{#if lib.exclude_from_suggestions}
													<span
														class="inline-flex items-center justify-center p-1 text-[var(--color-surface-text-muted)]"
														title="Hidden from dashboard suggestions"
														aria-label="Hidden from dashboard suggestions"
													>
														<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
															<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13.875 18.825A10.05 10.05 0 0112 19c-4.478 0-8.268-2.943-9.543-7a9.97 9.97 0 011.563-3.029m5.858.908a3 3 0 114.243 4.243M9.878 9.878l4.242 4.242M9.88 9.88l-3.29-3.29m7.532 7.532l3.29 3.29M3 3l18 18"></path>
														</svg>
													</span>
												{/if}
												{#if lib.metadata_protection_enabled}
													<span
														class="inline-flex items-center justify-center p-1 text-[var(--color-primary-400)]"
														title="Protected: existing metadata won't be overwritten"
														aria-label="Metadata protected"
													>
														<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
															<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"></path>
														</svg>
													</span>
												{/if}
											</div>
											<span class="h-4 w-px bg-[var(--color-surface-border)]" aria-hidden="true"></span>
										{/if}
										<div class="settings-list-row-actions flex items-center gap-1">
											<button
												type="button"
												onclick={() => scanLibrary(lib)}
												disabled={isLibraryScanActive(lib)}
												class="rounded-md p-1.5 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-primary-400)] disabled:cursor-not-allowed disabled:opacity-60"
												title="Scan Library"
												aria-label="Scan {lib.name}"
											>
												<svg class="h-4 w-4 {isLibraryScanActive(lib) ? 'animate-scan-spin text-[var(--color-primary-400)]' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
												</svg>
											</button>
											<button
												type="button"
												onclick={() => openLibraryModal(lib)}
												class="rounded-md p-1.5 text-[var(--color-surface-text-muted)] transition-colors hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
												title="Edit Library"
												aria-label="Edit {lib.name}"
											>
												<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z"></path>
												</svg>
											</button>
											<button
												type="button"
												onclick={() => deleteLibrary(lib)}
												disabled={deletingLibraryId === lib.id}
												class="rounded-md p-1.5 text-red-400 transition-colors hover:bg-red-500/10 hover:text-red-300 disabled:opacity-50"
												title="Delete Library"
												aria-label="Delete {lib.name}"
											>
												{#if deletingLibraryId === lib.id}
													<svg class="h-4 w-4 animate-scan-spin" fill="none" stroke="currentColor" viewBox="0 0 24 24">
														<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
													</svg>
												{:else}
													<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
														<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"></path>
													</svg>
												{/if}
											</button>
										</div>
									</div>
								</div>
							{/each}
						</div>
					{:else}
						<div class="px-5 py-10 text-center">
							<svg class="mx-auto mb-2 h-10 w-10 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
								<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 012-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10"></path>
							</svg>
							<p class="text-sm text-[var(--color-surface-text-muted)]">No libraries configured</p>
						</div>
					{/if}
				</div>

				<!-- Removed Books (Re-Import Prevention) -->
				<RemovedBooksPanel
					libraries={settings.libraries ?? []}
					onScanLibraries={triggerScan}
				/>

				<!-- Book Covers -->
				<div class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
					<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
						<div class="flex items-center space-x-3">
							<div class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
								<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 20l9-5-9-5-9 5 9 5zm0-10l9-5-9-5-9 5 9 5z"></path>
								</svg>
							</div>
							<div class="min-w-0 space-y-0.5">
								<h2 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Book Covers</h2>
								<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Configure cover framing and regenerate stored thumbnails</p>
							</div>
						</div>
					</div>
					<div class="space-y-4 p-5">
						<label class="settings-toggle-row settings-toggle-row-description">
							<span>
								<span class="block text-sm font-medium text-[var(--color-surface-text)]">Preserve Full Cover Art</span>
								<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Fit the entire cover into a filled frame without trimming edges.</span>
							</span>
							<input
								type="checkbox"
								checked={bookCoverSettings.preserve_full_cover}
								onchange={(e) => updateBookCoverSetting('preserve_full_cover', e.currentTarget.checked)}
								class="settings-switch"
							/>
						</label>

						<div class="flex flex-col gap-3 border-t border-[var(--color-surface-border)] pt-4 sm:flex-row sm:items-center sm:justify-between">
							<div class="min-w-0">
								<div class="text-sm font-medium text-[var(--color-surface-text)]">Wide Comic Spread Fallback</div>
								<p class="mt-0.5 text-xs text-[var(--color-surface-text-muted)]">Used when a comic's first page is a double-page spread. Override per library in Edit Library.</p>
							</div>
							<div class="sm:w-64 sm:flex-shrink-0">
								<ChoiceChips
									label="Wide Comic Spread Fallback"
									value={bookCoverSettings.comic_spread_fallback}
									options={globalComicSpreadFallbackOptions}
									onchange={(value) => updateBookCoverSetting('comic_spread_fallback', value)}
								/>
							</div>
						</div>

						{#if !bookCoverSettings.preserve_full_cover}
							<div class="space-y-4 border-t border-[var(--color-surface-border)] pt-4">
								<div class="grid grid-cols-1 gap-4 md:grid-cols-2">
									<label class="settings-toggle-row settings-toggle-row-description">
										<span>
											<span class="block text-sm font-medium text-[var(--color-surface-text)]">Vertical Cover Cropping</span>
											<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Crop very tall covers from the top</span>
										</span>
										<input
											type="checkbox"
											checked={bookCoverSettings.vertical_cropping}
											onchange={(e) => updateBookCoverSetting('vertical_cropping', e.currentTarget.checked)}
											class="settings-switch"
										/>
									</label>
									<label class="settings-toggle-row settings-toggle-row-description">
										<span>
											<span class="block text-sm font-medium text-[var(--color-surface-text)]">Horizontal Cover Cropping</span>
											<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Crop very wide covers from the left</span>
										</span>
										<input
											type="checkbox"
											checked={bookCoverSettings.horizontal_cropping}
											onchange={(e) => updateBookCoverSetting('horizontal_cropping', e.currentTarget.checked)}
											class="settings-switch"
										/>
									</label>
								</div>
								{#if bookCoverSettings.vertical_cropping || bookCoverSettings.horizontal_cropping}
									<div class="grid grid-cols-1 gap-4 border-l-2 border-[var(--color-surface-border)] pl-4 md:grid-cols-2">
										<div>
											<div class="mb-2 text-sm font-medium text-[var(--color-surface-text)]">Aspect Ratio Threshold</div>
											<div class="flex items-center gap-3">
												<input
													type="range"
													min="1.25"
													max="5"
													step="0.05"
													value={bookCoverSettings.aspect_ratio_threshold}
													oninput={(e) => updateBookCoverSetting('aspect_ratio_threshold', parseFloat(e.currentTarget.value))}
													class="reader-range-input flex-1"
												/>
												<input
													type="number"
													min="1.25"
													max="5"
													step="0.05"
													value={bookCoverSettings.aspect_ratio_threshold}
													oninput={(e) => updateBookCoverSetting('aspect_ratio_threshold', parseFloat(e.currentTarget.value))}
													class="w-24 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 font-mono text-sm text-[var(--color-surface-text)]"
												/>
											</div>
										</div>
										<label class="settings-toggle-row settings-toggle-row-description">
											<span>
												<span class="block text-sm font-medium text-[var(--color-surface-text)]">Smart Cropping</span>
												<span class="mt-0.5 block text-xs text-[var(--color-surface-text-muted)]">Skip uniform margins when cropping</span>
											</span>
											<input
												type="checkbox"
												checked={bookCoverSettings.smart_cropping}
												onchange={(e) => updateBookCoverSetting('smart_cropping', e.currentTarget.checked)}
												class="settings-switch"
											/>
										</label>
									</div>
								{/if}
							</div>
						{/if}
					</div>
					<div class="flex flex-wrap items-center justify-between gap-3 border-t border-[var(--color-surface-border)] bg-[var(--color-surface-base)]/40 px-5 py-3.5">
						<div class="flex flex-wrap items-center gap-2">
							<button
								type="button"
								onclick={() => regenerateBookCovers('missing')}
								disabled={coverRegenerating}
								class="h-9 whitespace-nowrap rounded-lg border border-[var(--color-surface-border)] px-3 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] disabled:opacity-50"
							>
								Regenerate Missing
							</button>
							<button
								type="button"
								onclick={() => regenerateBookCovers('all')}
								disabled={coverRegenerating}
								class="h-9 whitespace-nowrap rounded-lg border border-[var(--color-surface-border)] px-3 text-sm font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] disabled:opacity-50"
							>
								{coverRegenerating ? 'Starting...' : 'Regenerate All'}
							</button>
							{#if coverActionMessage}
								<span class="text-xs text-[var(--color-primary-400)]">{coverActionMessage}</span>
							{:else if coverSettingsDirty}
								<span class="text-xs text-[var(--color-surface-text-muted)]">Save settings before regenerating to apply changes.</span>
							{/if}
						</div>
						<button
							type="button"
							onclick={saveBookCoverSettings}
							disabled={coverSettingsSaving || (!coverSettingsDirty && !coverSettingsSaved)}
							class="accent-action h-9 whitespace-nowrap rounded-lg px-4 text-sm font-medium transition-colors"
						>
							{coverSettingsSaved ? 'Saved' : coverSettingsSaving ? 'Saving...' : 'Save Cover Settings'}
						</button>
					</div>
				</div>
			</div>
		{:else if activeTab === 'opds'}
			<OpdsPanel />
		{:else if activeTab === 'jobs'}
			<JobsPanel />
		{:else if activeTab === 'system'}
			<SystemPanel />
		{/if}
	</div>
</div>

<LibraryModal
	open={showLibraryModal}
	library={editingLibrary}
	isScanActive={(library) => isLibraryScanActive(library)}
	onClose={closeLibraryModal}
	onSaved={handleLibrarySaved}
	onScan={(library) => scanLibrary(library)}
	onRegenerateCovers={(library, mode) => regenerateLibraryCovers(library, mode)}
	onMetadataProtectionChanged={handleLibraryMetadataProtectionChanged}
/>

<style>
	.settings-tab-scroll {
		overflow-y: hidden;
		overflow-y: clip;
		overscroll-behavior-y: none;
		touch-action: pan-x;
		align-items: flex-end;
		contain: paint;
		scrollbar-width: thin;
		scrollbar-color: var(--color-surface-border) transparent;
		-webkit-overflow-scrolling: touch;
	}

	.settings-tab-scroll::-webkit-scrollbar:vertical {
		display: none;
		width: 0;
	}

	.settings-tab-button {
		flex: 0 0 auto;
		white-space: nowrap;
	}

	.settings-tab-indicator {
		position: absolute;
		bottom: 0;
		left: 0;
		height: 2px;
		border-radius: 999px;
		background: var(--color-primary-500);
		pointer-events: none;
		transition: transform 160ms ease-out, width 160ms ease-out, opacity 120ms ease-out;
	}

	.settings-library-icon :global(svg) {
		display: block;
		width: 100%;
		height: 100%;
		overflow: visible;
	}
</style>
