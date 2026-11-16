<script lang="ts">
	import { onMount } from 'svelte';
	import ChoiceChips from '$lib/components/ChoiceChips.svelte';
	import ReaderSwitch from '$lib/components/ReaderSwitch.svelte';
	import ThemedSelect from '$lib/components/ThemedSelect.svelte';
	import { appActivity } from '$lib/stores';
	import { currentTheme } from '$lib/stores/theme';
	import { describeCron } from '$lib/utils/cron';
	import { scheduleFields, scheduleCron, type ScheduleFields } from '$lib/utils/task-schedules';

	type Task = { id: string; enabled: boolean; cron: string; keep_last?: number; next_run?: number; next_run_display?: string };
	type Draft = Task & ScheduleFields & { saved: Task; saving: boolean; running: boolean; error: string; message: string };
	let { onbackupqueued }: { onbackupqueued?: () => void } = $props();
	let tasks = $state<Draft[]>([]);
	let loading = $state(true);
	let error = $state('');
	let timeZone = $state('');
	let zoneOffset = $state('');
	const names: Record<string, string> = { library_scan: 'Library scans', metadata_refresh: 'Metadata refresh', database_backup: 'Database backups' };
	const descriptions: Record<string, string> = {
		library_scan: 'Check all libraries for new, changed, or missing files. File-watcher imports and startup scans are independent.',
		metadata_refresh: 'Fill missing titles or covers for up to 100 books per run. Metadata protection still applies.',
		database_backup: 'Back up the database and retain the most recent copies.'
	};
	const presets = [{ id: 'daily', name: 'Daily' }, { id: 'weekly', name: 'Weekly' }, { id: 'hours', name: 'Every few hours' }, { id: 'custom', name: 'Custom cron' }];
	const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'].map((label, value) => ({ label, value: String(value) }));
	const intervals = [1, 2, 3, 4, 6, 8, 12].map(value => ({ value: String(value), label: `Every ${value} ${value === 1 ? 'hour' : 'hours'}` }));

	function draft(task: Task): Draft { return { ...task, ...scheduleFields(task.cron), saved: { ...task }, saving: false, running: false, error: '', message: '' }; }
	function invalid(task: Draft): string {
		if (task.id === 'database_backup' && (!Number.isInteger(task.keep_last) || (task.keep_last ?? 0) < 1)) return 'Keep last must be at least 1.';
		return task.enabled ? describeCron(scheduleCron(task)).error : '';
	}
	function nextRun(task: Draft): string {
		if (!task.saved.enabled) return 'Not scheduled';
		if (!task.saved.next_run) return 'No upcoming run';
		if (task.saved.next_run_display) return task.saved.next_run_display;
		const options: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' };
		try { return new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(new Date(task.saved.next_run * 1000)); }
		catch { return new Date(task.saved.next_run * 1000).toLocaleString(); }
	}
	async function load() {
		loading = true; error = '';
		try {
			const response = await fetch('/api/settings/tasks', { cache: 'no-store' });
			if (!response.ok) throw new Error('Unable to load scheduled tasks.');
			const data = await response.json();
			tasks = data.tasks.map(draft); timeZone = data.time_zone; zoneOffset = data.zone_offset;
		} catch (reason) { error = reason instanceof Error ? reason.message : 'Unable to load scheduled tasks.'; }
		finally { loading = false; }
	}
	async function save(task: Draft) {
		if (invalid(task)) return;
		task.saving = true; task.error = ''; task.message = '';
		try {
			const response = await fetch(`/api/settings/tasks/${task.id}`, {
				method: 'PUT', headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ enabled: task.enabled, cron: scheduleCron(task), ...(task.id === 'database_backup' ? { keep_last: task.keep_last } : {}) })
			});
			const data = await response.json();
			if (!response.ok) throw new Error(data.error || 'Unable to save schedule.');
			Object.assign(task, draft(data), { message: 'Saved. Changes take effect immediately.' });
		} catch (reason) { task.error = reason instanceof Error ? reason.message : 'Unable to save schedule.'; }
		finally { task.saving = false; }
	}
	async function run(task: Draft) {
		task.running = true; task.error = ''; task.message = '';
		try {
			const response = await fetch(`/api/settings/tasks/${task.id}/run`, { method: 'POST' });
			const data = await response.json();
			if (!response.ok) throw new Error(data.error || 'Unable to start task.');
			task.message = 'Task queued. Follow its progress in Activity.';
			if (data.warning) task.error = data.warning;
			void appActivity.refresh();
			if (task.id === 'database_backup') onbackupqueued?.();
		} catch (reason) { task.error = reason instanceof Error ? reason.message : 'Unable to start task.'; }
		finally { task.running = false; }
	}
	onMount(load);
</script>

<section style:color-scheme={['light', 'lighter'].includes($currentTheme.surface) ? 'light' : 'dark'} id="scheduled-tasks" aria-labelledby="scheduled-tasks-title" class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)]">
	<div class="border-b border-[var(--color-surface-border)] px-5 py-4">
		<h2 id="scheduled-tasks-title" class="text-lg font-semibold text-[var(--color-surface-text)]">Scheduled Tasks</h2>
		<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">Schedules use server time: {timeZone || 'Loading…'}{zoneOffset ? ` (${zoneOffset})` : ''}.</p>
		<p class="mt-2 text-xs text-[var(--color-surface-text-muted)]">Disabling a schedule stops future scheduled runs. Manage running jobs in <a class="text-[var(--color-primary-400)] underline" href="/settings?tab=activity">Activity</a>. Run now works even when a schedule is disabled.</p>
	</div>
	{#if loading}<p class="p-5 text-sm text-[var(--color-surface-text-muted)]">Loading scheduled tasks…</p>
	{:else if error}<div class="p-5"><p role="alert" class="text-sm text-red-400">{error}</p><button type="button" onclick={load} class="accent-action mt-3 rounded-lg px-3 py-2 text-sm">Retry</button></div>
	{:else}
		<div class="grid gap-4 p-4 xl:grid-cols-3">
			{#each tasks as task (task.id)}
				{@const feedback = describeCron(scheduleCron(task))}
				<article aria-label={names[task.id]} class="flex min-w-0 flex-col rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
					<h3 class="font-semibold text-[var(--color-surface-text)]">{names[task.id]}</h3>
					<p class="mt-1 text-xs leading-5 text-[var(--color-surface-text-muted)]">{descriptions[task.id]}</p>
					<ReaderSwitch label={`Schedule ${names[task.id].toLowerCase()}`} checked={task.enabled} disabled={task.saving} onchange={(value) => task.enabled = value} />
					<fieldset disabled={task.saving} class="grid gap-3">
						<legend class="mb-2 text-xs font-medium text-[var(--color-surface-text-muted)]">Frequency</legend>
						<ChoiceChips label={`${names[task.id]} frequency`} value={task.preset} options={presets} onchange={(value) => task.preset = value as ScheduleFields['preset']} />
						{#if task.preset === 'daily' || task.preset === 'weekly'}
							<label class="text-sm text-[var(--color-surface-text)]">Time (server time)<input type="time" bind:value={task.time} class="task-input mt-1 block w-full" /></label>
							{#if task.preset === 'weekly'}<ThemedSelect id={`${task.id}-weekday`} label="Day of week" bind:value={task.weekday} options={weekdays} />{/if}
						{:else if task.preset === 'hours'}<ThemedSelect id={`${task.id}-hours`} label="Interval" bind:value={task.hours} options={intervals} />
						{:else}<label class="text-sm text-[var(--color-surface-text)]">Cron expression<input type="text" bind:value={task.cron} spellcheck="false" placeholder="0 4 * * *" aria-invalid={task.enabled && !!feedback.error} aria-describedby={`${task.id}-cron-feedback`} class="task-input mt-1 block w-full font-mono" /></label>{/if}
						<p id={`${task.id}-cron-feedback`} class="text-xs {task.enabled && feedback.error ? 'text-red-400' : 'text-[var(--color-surface-text-muted)]'}">{feedback.error || feedback.description || 'Choose a schedule.'}</p>
						{#if task.id === 'database_backup'}<label class="text-sm text-[var(--color-surface-text)]">Keep last backups<input type="number" min="1" step="1" aria-invalid={!Number.isInteger(task.keep_last) || (task.keep_last ?? 0) < 1} bind:value={task.keep_last} class="task-input mt-1 block w-full" /></label>{#if !Number.isInteger(task.keep_last) || (task.keep_last ?? 0) < 1}<p class="text-xs text-red-400">Keep last must be at least 1.</p>{/if}{/if}
					</fieldset>
					<p class="mt-4 text-xs text-[var(--color-surface-text-muted)]">Current next run: {nextRun(task)}</p>
					<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">Save to apply schedule changes.</p>
					{#if task.error}<p role="alert" class="mt-3 text-sm text-red-400">{task.error}</p>{/if}
					{#if task.message}<p role="status" class="mt-3 text-xs text-[var(--color-surface-text)]">{task.message} {#if task.message.startsWith('Task queued')}<a href="/settings?tab=activity" class="text-[var(--color-primary-400)] underline">View Activity</a>{/if}</p>{/if}
					<div class="mt-auto flex flex-wrap gap-2 pt-4">
						<button type="button" onclick={() => save(task)} disabled={task.saving || !!invalid(task)} class="accent-action rounded-lg px-3 py-2 text-sm">{task.saving ? 'Saving…' : 'Save schedule'}</button>
						<button type="button" onclick={() => run(task)} disabled={task.running || task.saving} class="rounded-lg border border-[var(--color-surface-border)] px-3 py-2 text-sm text-[var(--color-surface-text)] hover:bg-[var(--color-surface-overlay)] disabled:opacity-50">{task.running ? 'Queueing…' : 'Run now'}</button>
					</div>
				</article>
			{/each}
		</div>
	{/if}
</section>

<style>
	.task-input { border: 1px solid var(--color-surface-border); border-radius: 8px; padding: 8px 12px; background: var(--color-surface-overlay); color: var(--color-surface-text); }
	.task-input:focus-visible { outline: 2px solid var(--color-primary-500); outline-offset: 2px; }
	fieldset:disabled { opacity: 0.6; }
</style>
