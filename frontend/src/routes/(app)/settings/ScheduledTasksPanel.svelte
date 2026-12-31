<script lang="ts">
	import { onMount } from 'svelte';
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
	import { appActivity } from '$lib/stores';
	import { currentTheme } from '$lib/stores/theme';
	import { describeCron } from '$lib/utils/cron';
	import { scheduleFields, scheduleCron, type ScheduleFields } from '$lib/utils/task-schedules';

	type Task = {
		id: string;
		enabled: boolean;
		cron: string;
		keep_last?: number;
		next_run?: number;
		next_run_display?: string;
	};
	type Draft = Task &
		ScheduleFields & {
			saved: Task;
			saving: boolean;
			running: boolean;
			error: string;
			message: string;
		};

	let { onbackupqueued }: { onbackupqueued?: () => void } = $props();
	let tasks = $state<Draft[]>([]);
	let loading = $state(true);
	let error = $state('');
	let timeZone = $state('');
	let zoneOffset = $state('');

	const names: Record<string, string> = {
		library_scan: 'Library Scans',
		metadata_refresh: 'Metadata Refresh',
		database_backup: 'Database Backups'
	};
	const descriptions: Record<string, string> = {
		library_scan: 'Check all libraries for new, changed, or missing files. File-watcher imports run independently.',
		metadata_refresh: 'Fill missing titles or covers for up to 100 books per run. Metadata protection still applies.',
		database_backup: 'Back up the SQLite database and retain the most recent copies.'
	};
	const presets = [
		{ id: 'daily', name: 'Daily' },
		{ id: 'weekly', name: 'Weekly' },
		{ id: 'hours', name: 'Every few hours' },
		{ id: 'custom', name: 'Custom cron' }
	];
	const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'].map(
		(label, value) => ({ label, value: String(value) })
	);
	const intervals = [1, 2, 3, 4, 6, 8, 12].map((value) => ({
		value: String(value),
		label: `Every ${value} ${value === 1 ? 'hour' : 'hours'}`
	}));

	function draft(task: Task): Draft {
		return {
			...task,
			...scheduleFields(task.cron),
			saved: { ...task },
			saving: false,
			running: false,
			error: '',
			message: ''
		};
	}

	function invalid(task: Draft): string {
		if (task.id === 'database_backup' && (!Number.isInteger(task.keep_last) || (task.keep_last ?? 0) < 1)) {
			return 'Keep last must be at least 1.';
		}
		return task.enabled ? describeCron(scheduleCron(task)).error : '';
	}

	function isDirty(task: Draft): boolean {
		if (task.enabled !== task.saved.enabled) return true;
		if (scheduleCron(task) !== task.saved.cron) return true;
		if (task.id === 'database_backup' && task.keep_last !== task.saved.keep_last) return true;
		return false;
	}

	function nextRun(task: Draft): string {
		if (!task.saved.enabled) return 'Disabled';
		if (!task.saved.next_run) return 'No upcoming run';
		if (task.saved.next_run_display) return `Next: ${task.saved.next_run_display}`;
		const options: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' };
		try {
			return `Next: ${new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(new Date(task.saved.next_run * 1000))}`;
		} catch {
			return `Next: ${new Date(task.saved.next_run * 1000).toLocaleString()}`;
		}
	}

	async function load() {
		loading = true;
		error = '';
		try {
			const response = await fetch('/api/settings/tasks', { cache: 'no-store' });
			if (!response.ok) throw new Error('Unable to load scheduled tasks.');
			const data = await response.json();
			tasks = data.tasks.map(draft);
			timeZone = data.time_zone;
			zoneOffset = data.zone_offset;
		} catch (reason) {
			error = reason instanceof Error ? reason.message : 'Unable to load scheduled tasks.';
		} finally {
			loading = false;
		}
	}

	async function save(task: Draft) {
		if (invalid(task)) return;
		task.saving = true;
		task.error = '';
		task.message = '';
		try {
			const response = await fetch(`/api/settings/tasks/${task.id}`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					enabled: task.enabled,
					cron: scheduleCron(task),
					...(task.id === 'database_backup' ? { keep_last: task.keep_last } : {})
				})
			});
			const data = await response.json();
			if (!response.ok) throw new Error(data.error || 'Unable to save schedule.');
			Object.assign(task, draft(data), { message: 'Saved.' });
		} catch (reason) {
			task.error = reason instanceof Error ? reason.message : 'Unable to save schedule.';
		} finally {
			task.saving = false;
		}
	}

	async function toggleEnabled(task: Draft, enabled: boolean) {
		task.enabled = enabled;
		task.error = '';
		task.message = '';
		if (!invalid(task)) {
			await save(task);
		}
	}

	async function run(task: Draft) {
		task.running = true;
		task.error = '';
		task.message = '';
		try {
			const response = await fetch(`/api/settings/tasks/${task.id}/run`, { method: 'POST' });
			const data = await response.json();
			if (!response.ok) throw new Error(data.error || 'Unable to start task.');
			task.message = 'Task queued.';
			if (data.warning) task.error = data.warning;
			void appActivity.refresh();
			if (task.id === 'database_backup') onbackupqueued?.();
		} catch (reason) {
			task.error = reason instanceof Error ? reason.message : 'Unable to start task.';
		} finally {
			task.running = false;
		}
	}

	onMount(load);
</script>

<section
	style:color-scheme={['light', 'lighter'].includes($currentTheme.surface) ? 'light' : 'dark'}
	id="scheduled-tasks"
	aria-labelledby="scheduled-tasks-title"
	class="overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]"
>
	<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-surface-border)] px-5 py-3.5">
		<div class="flex min-w-0 items-center gap-3">
			<div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-[var(--color-primary-500)]/20">
				<svg class="h-5 w-5 text-[var(--color-primary-400)]" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"></path>
				</svg>
			</div>
			<div class="min-w-0 space-y-0.5">
				<h2 id="scheduled-tasks-title" class="text-lg font-semibold leading-6 text-[var(--color-surface-text)]">Scheduled Tasks</h2>
				<p class="text-sm leading-5 text-[var(--color-surface-text-muted)]">
					Server time: {timeZone || 'Loading…'}{zoneOffset ? ` (${zoneOffset})` : ''} · Monitor runs in
					<a class="text-[var(--color-primary-400)] underline hover:text-[var(--color-primary-300)]" href="/settings?tab=activity">Activity</a>
				</p>
			</div>
		</div>
	</div>

	{#if loading}
		<p class="p-5 text-sm text-[var(--color-surface-text-muted)]">Loading scheduled tasks…</p>
	{:else if error}
		<div class="p-5">
			<p role="alert" class="text-sm text-red-400">{error}</p>
			<button type="button" onclick={load} class="accent-action mt-3 rounded-lg px-3 py-2 text-sm">Retry</button>
		</div>
	{:else}
		<div class="divide-y divide-[var(--color-surface-border)]">
			{#each tasks as task (task.id)}
				{@const feedback = describeCron(scheduleCron(task))}
				{@const dirty = isDirty(task)}
				<article aria-label={names[task.id]} class="settings-list-row px-5 py-4">
					<div class="flex flex-wrap items-start justify-between gap-3">
						<div class="settings-list-row-content min-w-0 flex-1 space-y-0.5">
							<div class="flex flex-wrap items-center gap-2">
								<h3 class="text-sm font-semibold text-[var(--color-surface-text)]">{names[task.id]}</h3>
								<span class="rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2 py-0.5 text-[11px] font-medium {task.saved.enabled ? 'text-[var(--color-primary-400)]' : 'text-[var(--color-surface-text-muted)]'}">
									{nextRun(task)}
								</span>
							</div>
							<p class="text-xs leading-5 text-[var(--color-surface-text-muted)]">{descriptions[task.id]}</p>
						</div>

						<div class="settings-list-row-actions flex shrink-0 items-center gap-3">
							<button
								type="button"
								onclick={() => run(task)}
								disabled={task.running || task.saving}
								class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-xs font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)] hover:bg-[var(--color-surface-overlay)] disabled:opacity-50"
							>
								{task.running ? 'Queueing…' : 'Run now'}
							</button>
							<input
								type="checkbox"
								checked={task.enabled}
								disabled={task.saving}
								onchange={(event) => toggleEnabled(task, event.currentTarget.checked)}
								class="settings-switch"
								aria-label={`Schedule ${names[task.id].toLowerCase()}`}
								title={task.enabled ? `Disable ${names[task.id].toLowerCase()}` : `Enable ${names[task.id].toLowerCase()}`}
							/>
						</div>
					</div>

					{#if task.enabled}
						<fieldset disabled={task.saving} class="mt-4 space-y-3 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
							<div class="flex flex-wrap items-center justify-between gap-3">
								<ChoiceChips
									label={`${names[task.id]} frequency`}
									value={task.preset}
									options={presets}
									onchange={(value) => (task.preset = value as ScheduleFields['preset'])}
								/>
								<span
									id={`${task.id}-cron-feedback`}
									class="text-xs {feedback.error ? 'text-red-400' : 'text-[var(--color-surface-text-muted)]'}"
								>
									{feedback.error || feedback.description || 'Choose a schedule.'}
								</span>
							</div>

							<div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
								{#if task.preset === 'daily' || task.preset === 'weekly'}
									<label class="block text-xs font-medium text-[var(--color-surface-text-muted)]">
										Time (server)
										<input
											type="time"
											bind:value={task.time}
											class="mt-1.5 block w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										/>
									</label>
									{#if task.preset === 'weekly'}
										<label class="block text-xs font-medium text-[var(--color-surface-text-muted)]">
											Day of week
											<select
												id={`${task.id}-weekday`}
												bind:value={task.weekday}
												class="mt-1.5 block w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
											>
												{#each weekdays as day}
													<option value={day.value}>{day.label}</option>
												{/each}
											</select>
										</label>
									{/if}
								{:else if task.preset === 'hours'}
									<label class="block text-xs font-medium text-[var(--color-surface-text-muted)]">
										Interval
										<select
											id={`${task.id}-hours`}
											bind:value={task.hours}
											class="mt-1.5 block w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										>
											{#each intervals as interval}
												<option value={interval.value}>{interval.label}</option>
											{/each}
										</select>
									</label>
								{:else}
									<label class="block text-xs font-medium text-[var(--color-surface-text-muted)] sm:col-span-2">
										Cron expression
										<input
											type="text"
											bind:value={task.cron}
											spellcheck="false"
											placeholder="0 4 * * *"
											aria-invalid={!!feedback.error}
											aria-describedby={`${task.id}-cron-feedback`}
											class="mt-1.5 block w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 font-mono text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										/>
									</label>
								{/if}

								{#if task.id === 'database_backup'}
									<label class="block text-xs font-medium text-[var(--color-surface-text-muted)]">
										Keep last backups
										<input
											type="number"
											min="1"
											step="1"
											aria-invalid={!Number.isInteger(task.keep_last) || (task.keep_last ?? 0) < 1}
											bind:value={task.keep_last}
											class="mt-1.5 block w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										/>
									</label>
								{/if}
							</div>

							{#if dirty}
								<div class="flex items-center justify-end pt-1">
									<button
										type="button"
										onclick={() => save(task)}
										disabled={task.saving || !!invalid(task)}
										class="accent-action rounded-lg px-3.5 py-1.5 text-xs font-medium transition-colors"
									>
										{task.saving ? 'Saving…' : 'Save schedule'}
									</button>
								</div>
							{/if}
						</fieldset>
					{/if}

					{#if task.error}
						<p role="alert" class="mt-2.5 text-xs text-red-400">{task.error}</p>
					{/if}
					{#if task.message}
						<p role="status" class="mt-2.5 text-xs text-emerald-300">
							{task.message}
							{#if task.message.startsWith('Task queued')}
								<a href="/settings?tab=activity" class="ml-1 text-[var(--color-primary-400)] underline">View Activity</a>
							{/if}
						</p>
					{/if}
				</article>
			{/each}
		</div>
	{/if}
</section>

<style>
	fieldset:disabled {
		opacity: 0.6;
	}
</style>
