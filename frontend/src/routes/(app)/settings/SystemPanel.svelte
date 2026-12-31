<script lang="ts">
	import { onMount } from 'svelte';
	import { appActivity } from '$lib/stores';
	import ScheduledTasksPanel from './ScheduledTasksPanel.svelte';

	type BackupItem = {
		name: string;
		size: number;
		modified_at: number;
		download_url: string;
		restore_url: string;
		delete_url: string;
	};

	type SystemInfo = {
		go_version: string;
		os_arch: string;
		uptime_seconds: number;
		db_size_bytes: number;
		covers_size_bytes: number;
		cache_size_bytes: number;
		backups_size_bytes: number;
		backup_count: number;
		library_count: number;
		collection_count: number;
		book_count: number;
		audio_count: number;
		file_count: number;
		media_tool_available: boolean;
		media_tool_path?: string;
	};

	let backupsLoading = $state(false);
	let backupError = $state('');
	let backups = $state<BackupItem[]>([]);
	let creatingBackup = $state(false);
	let systemInfo = $state<SystemInfo | null>(null);
	let systemInfoLoading = $state(true);

	function formatTime(value: number) {
		return new Intl.DateTimeFormat(undefined, {
			month: 'short',
			day: 'numeric',
			year: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		}).format(new Date(value * 1000));
	}

	function formatFileSize(bytes: number) {
		if (!bytes || bytes <= 0) return '0 B';
		const units = ['B', 'KB', 'MB', 'GB', 'TB'];
		let size = bytes;
		let unit = 0;
		while (size >= 1024 && unit < units.length - 1) {
			size /= 1024;
			unit += 1;
		}
		const digits = unit === 0 ? 0 : 1;
		return `${size.toFixed(digits)} ${units[unit]}`;
	}

	function formatUptime(seconds: number): string {
		const s = Math.max(0, Math.floor(seconds || 0));
		const days = Math.floor(s / 86400);
		const hours = Math.floor((s % 86400) / 3600);
		const minutes = Math.floor((s % 3600) / 60);
		if (days > 0) return `${days}d ${hours}h`;
		if (hours > 0) return `${hours}h ${minutes}m`;
		return `${minutes}m`;
	}

	async function loadBackups() {
		backupsLoading = true;
		backupError = '';
		try {
			const res = await fetch('/api/backups', { cache: 'no-store' });
			if (res.ok) {
				const data = await res.json();
				backups = data.items ?? [];
			} else {
				backupError = 'Unable to load backups.';
			}
		} catch (error) {
			console.error('Failed to load backups:', error);
			backupError = 'Unable to load backups.';
		} finally {
			backupsLoading = false;
		}
	}

	async function loadSystemInfo() {
		systemInfoLoading = true;
		try {
			const res = await fetch('/api/settings/system-info', { cache: 'no-store' });
			if (res.ok) {
				systemInfo = await res.json();
			}
		} catch (error) {
			console.error('Failed to load system info:', error);
		} finally {
			systemInfoLoading = false;
		}
	}

	async function createBackupNow() {
		creatingBackup = true;
		backupError = '';
		const pendingJob = appActivity.startPendingJob({
			job_type: 'database_backup',
			title: 'Database backup',
			total_items: 1,
			payload: { trigger: 'manual' }
		});
		try {
			const res = await fetch('/api/backups', { method: 'POST' });
			if (!res.ok) {
				appActivity.failPendingJob(pendingJob, 'Unable to queue backup.');
				throw new Error('Failed to create backup');
			}
			const job = await res.json();
			if (job?.id) {
				appActivity.confirmPendingJob(pendingJob, job);
			} else {
				appActivity.confirmPendingJob(pendingJob);
			}
			await appActivity.refresh();
			await Promise.all([loadBackups(), loadSystemInfo()]);
		} catch (error) {
			console.error('Failed to create backup:', error);
			appActivity.failPendingJob(pendingJob, 'Unable to queue backup.');
			backupError = 'Unable to queue backup.';
		} finally {
			creatingBackup = false;
		}
	}

	async function restoreBackup(item: BackupItem) {
		if (!confirm(`Restore backup "${item.name}"? This will replace the live database.`)) return;
		try {
			const res = await fetch(item.restore_url, { method: 'POST' });
			if (!res.ok) {
				throw new Error('Failed to restore backup');
			}
			await Promise.all([loadBackups(), loadSystemInfo()]);
		} catch (error) {
			console.error('Failed to restore backup:', error);
			backupError = 'Unable to restore backup.';
		}
	}

	async function deleteBackup(item: BackupItem) {
		if (!confirm(`Delete backup "${item.name}"?`)) return;
		try {
			const res = await fetch(item.delete_url, { method: 'DELETE' });
			if (!res.ok) {
				throw new Error('Failed to delete backup');
			}
			await Promise.all([loadBackups(), loadSystemInfo()]);
		} catch (error) {
			console.error('Failed to delete backup:', error);
			backupError = 'Unable to delete backup.';
		}
	}

	onMount(() => {
		void Promise.all([loadBackups(), loadSystemInfo()]);
	});
</script>

<div class="flex flex-col gap-6">
	<ScheduledTasksPanel onbackupqueued={() => { void loadBackups(); void loadSystemInfo(); }} />

	<section class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
			<div class="flex min-w-0 items-center gap-3">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 7v10c0 2 3.582 4 8 4s8-2 8-4V7M4 7c0 2 3.582 4 8 4s8-2 8-4M4 7c0-2 3.582-4 8-4s8 2 8 4m0 5c0 2-3.582 4-8 4s-8-2-8-4"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<div class="flex items-center gap-2">
						<h3 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Backups</h3>
						{#if !backupsLoading}
							<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-xs font-medium text-[var(--color-surface-text-muted)]">
								{backups.length}
							</span>
						{/if}
					</div>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Create, download, and restore SQLite database snapshots</p>
				</div>
			</div>
			<div class="flex items-center gap-2">
				<button
					type="button"
					onclick={loadBackups}
					disabled={backupsLoading}
					class="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-[var(--color-surface-border)] text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:cursor-wait disabled:opacity-60"
					title="Refresh backups"
					aria-label="Refresh backups"
				>
					<svg class="h-4 w-4 {backupsLoading ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
					</svg>
				</button>
				<button
					type="button"
					onclick={createBackupNow}
					disabled={creatingBackup}
					class="accent-action rounded-lg px-3.5 py-2 text-sm font-medium transition-colors"
				>
					{creatingBackup ? 'Queueing…' : 'Backup Now'}
				</button>
			</div>
		</div>

		<div class="p-5">
			{#if backupsLoading && backups.length === 0}
				<p class="text-sm text-[var(--color-surface-text-muted)]">Loading backups…</p>
			{:else if backupError}
				<p class="text-sm text-red-300">{backupError}</p>
			{:else if backups.length === 0}
				<p class="text-sm text-[var(--color-surface-text-muted)]">No backups yet. Create one manually or enable scheduled backups above.</p>
			{:else}
				<div class="max-h-80 divide-y divide-[var(--color-surface-border)] overflow-y-auto rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)]">
					{#each backups as item (item.name)}
						<div class="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5 transition-colors hover:bg-[var(--color-surface-overlay)]/60">
							<div class="min-w-0 flex-1">
								<div class="truncate font-mono text-sm font-medium text-[var(--color-surface-text)]">{item.name}</div>
								<div class="text-xs text-[var(--color-surface-text-muted)]">
									{formatFileSize(item.size)} · {formatTime(item.modified_at)}
								</div>
							</div>
							<div class="flex shrink-0 items-center gap-1.5">
								<a
									href={item.download_url}
									download={item.name}
									data-sveltekit-reload
									class="rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 py-1 text-xs font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)]/60"
								>
									Download
								</a>
								<button
									type="button"
									onclick={() => restoreBackup(item)}
									class="rounded-md border border-amber-500/30 bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-200 transition-colors hover:bg-amber-500/20"
								>
									Restore
								</button>
								<button
									type="button"
									onclick={() => deleteBackup(item)}
									class="rounded-md border border-red-500/30 bg-red-500/10 px-2.5 py-1 text-xs font-medium text-red-200 transition-colors hover:bg-red-500/20"
								>
									Delete
								</button>
							</div>
						</div>
					{/each}
				</div>
			{/if}
		</div>
	</section>

	<section class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
		<div class="flex items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
			<div class="flex min-w-0 items-center gap-3">
				<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
					<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
						<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"></path>
					</svg>
				</div>
				<div class="min-w-0 space-y-0.5">
					<h3 class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">System Info & About</h3>
					<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">Storage usage, catalog totals, and runtime diagnostics</p>
				</div>
			</div>
			<button
				type="button"
				onclick={loadSystemInfo}
				disabled={systemInfoLoading}
				class="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-[var(--color-surface-border)] text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)] disabled:opacity-60"
				title="Refresh system info"
				aria-label="Refresh system info"
			>
				<svg class="h-4 w-4 {systemInfoLoading ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
				</svg>
			</button>
		</div>

		<div class="space-y-4 p-5">
			{#if systemInfo}
				<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-3.5">
						<div class="text-xs font-medium text-[var(--color-surface-text-muted)]">Catalog</div>
						<div class="mt-1 text-base font-semibold text-[var(--color-surface-text)]">
							{systemInfo.book_count.toLocaleString()} books
						</div>
						<div class="mt-0.5 text-xs text-[var(--color-surface-text-muted)]">
							{systemInfo.file_count.toLocaleString()} files · {systemInfo.audio_count.toLocaleString()} audio · {systemInfo.library_count} libraries · {systemInfo.collection_count} collections
						</div>
					</div>

					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-3.5">
						<div class="text-xs font-medium text-[var(--color-surface-text-muted)]">Database & Backups</div>
						<div class="mt-1 text-base font-semibold text-[var(--color-surface-text)]">
							{formatFileSize(systemInfo.db_size_bytes)}
						</div>
						<div class="mt-0.5 text-xs text-[var(--color-surface-text-muted)]">
							Backups: {formatFileSize(systemInfo.backups_size_bytes)} ({systemInfo.backup_count})
						</div>
					</div>

					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-3.5">
						<div class="text-xs font-medium text-[var(--color-surface-text-muted)]">Covers & Book Cache</div>
						<div class="mt-1 text-base font-semibold text-[var(--color-surface-text)]">
							{formatFileSize(systemInfo.covers_size_bytes + systemInfo.cache_size_bytes)}
						</div>
						<div class="mt-0.5 text-xs text-[var(--color-surface-text-muted)]">
							Covers: {formatFileSize(systemInfo.covers_size_bytes)} · Cache: {formatFileSize(systemInfo.cache_size_bytes)}
						</div>
					</div>

					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-3.5">
						<div class="text-xs font-medium text-[var(--color-surface-text-muted)]">Runtime & Media Tool</div>
						<div class="mt-1 flex items-center gap-2 text-base font-semibold text-[var(--color-surface-text)]">
							<span>{systemInfo.go_version}</span>
							<span class="rounded-full px-2 py-0.5 text-[10px] font-semibold {systemInfo.media_tool_available ? 'bg-emerald-500/15 text-emerald-300' : 'bg-amber-500/15 text-amber-300'}">
								{systemInfo.media_tool_available ? 'Blood media ready' : 'Media tool missing'}
							</span>
						</div>
						<div class="mt-0.5 truncate text-xs text-[var(--color-surface-text-muted)]" title={systemInfo.media_tool_path || ''}>
							{systemInfo.os_arch} · Uptime {formatUptime(systemInfo.uptime_seconds)}
						</div>
					</div>
				</div>
			{:else if systemInfoLoading}
				<p class="text-sm text-[var(--color-surface-text-muted)]">Loading system diagnostics…</p>
			{/if}

			<div class="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--color-surface-border)] pt-3 text-xs text-[var(--color-surface-text-muted)]">
				<span>Cryptorum — single-user self-hosted digital library.</span>
				<div class="flex flex-wrap items-center gap-1.5">
					<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-[var(--color-surface-text)]">Go</span>
					<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-[var(--color-surface-text)]">SvelteKit</span>
					<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-[var(--color-surface-text)]">SQLite</span>
					<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-[var(--color-surface-text)]">Blood</span>
				</div>
			</div>
		</div>
	</section>
</div>
