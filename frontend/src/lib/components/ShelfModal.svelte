<script lang="ts">
	import { untrack } from 'svelte';
	import LibraryIconPicker from '$lib/components/LibraryIconPicker.svelte';
	import {
		DEFAULT_MAGIC_SHELF_ICON,
		DEFAULT_SHELF_ICON,
		parseLibraryIcon
	} from '$lib/utils/library-icons';

	interface ShelfCondition {
		field: string;
		operator: string;
		value: any;
	}

	interface SelectOption {
		value: string;
		label: string;
	}

	interface ExcludedBook {
		id: number;
		title: string;
		authors: string;
		cover_path?: string;
		created_at?: number;
	}

	interface Shelf {
		id?: number;
		name?: string;
		icon?: string;
		is_magic?: number;
		rules_json?: string;
		sort_by?: string;
		sort_dir?: string;
		book_count?: number;
		excluded_count?: number;
	}

	interface Props {
		open: boolean;
		mode?: 'create' | 'edit';
		shelf?: Shelf | null;
		initialMagic?: boolean;
		onClose?: () => void;
		onSaved?: (shelf: Shelf) => void;
	}

	let {
		open = false,
		mode = 'create',
		shelf = null,
		initialMagic = false,
		onClose,
		onSaved
	}: Props = $props();

	let shelfName = $state('');
	let shelfIcon = $state(DEFAULT_SHELF_ICON);
	let conditions = $state<ShelfCondition[]>([]);
	let isSubmitting = $state(false);
	let isConvertingToManual = $state(false);
	let showShelfIconPicker = $state(false);
	let errorMessage = $state('');
	let exclusions = $state<ExcludedBook[]>([]);
	let loadingExclusions = $state(false);
	let restoringBookId = $state<number | null>(null);
	let clearingExclusions = $state(false);
	let previewMatchCount = $state<number | null>(null);
	let previewLoading = $state(false);
	let previewTimer: ReturnType<typeof setTimeout> | null = null;
	let previewRequestToken = 0;

	let hasRules = $derived(conditions.length > 0);
	let currentShelfIcon = $derived(parseLibraryIcon(shelfIcon));
	let isEditing = $derived(mode === 'edit' && !!shelf?.id);
	let lastResetKey = '';

	const fieldOptions = [
		{ value: 'status', label: 'Reading Status' },
		{ value: 'authors', label: 'Author' },
		{ value: 'series', label: 'Series' },
		{ value: 'tags', label: 'Tags' },
		{ value: 'publisher', label: 'Publisher' },
		{ value: 'language', label: 'Language' },
		{ value: 'rating', label: 'Rating' },
		{ value: 'page_count', label: 'Page Count' }
	];

	const operatorOptionsByField: Record<string, SelectOption[]> = {
		status: [
			{ value: 'equals', label: 'Equals' },
			{ value: 'not_equals', label: 'Not Equals' }
		],
		authors: [{ value: 'contains', label: 'Contains' }],
		series: [
			{ value: 'equals', label: 'Equals' },
			{ value: 'contains', label: 'Contains' }
		],
		tags: [{ value: 'contains', label: 'Contains' }],
		publisher: [
			{ value: 'equals', label: 'Equals' },
			{ value: 'contains', label: 'Contains' }
		],
		language: [{ value: 'equals', label: 'Equals' }],
		rating: [
			{ value: 'equals', label: 'Equals' },
			{ value: 'greater_than', label: 'Greater Than' },
			{ value: 'less_than', label: 'Less Than' }
		],
		page_count: [
			{ value: 'equals', label: 'Equals' },
			{ value: 'greater_than', label: 'Greater Than' },
			{ value: 'less_than', label: 'Less Than' }
		]
	};

	const statusOptions = [
		{ value: 'unread', label: 'Unread' },
		{ value: 'reading', label: 'Reading' },
		{ value: 'finished', label: 'Finished' }
	];
	const shelfSortOptions = [
		{ value: 'title', label: 'Title' },
		{ value: 'authors', label: 'Author' },
		{ value: 'series', label: 'Series' },
		{ value: 'added_at', label: 'Date Added' },
		{ value: 'last_read', label: 'Last Read' }
	];
	let shelfSortBy = $state('title');
	let shelfSortDir = $state<'asc' | 'desc'>('asc');

	function getDefaultCondition(): ShelfCondition {
		return { field: 'status', operator: 'equals', value: 'unread' };
	}

	function parseShelfConditions(rawRules: string | undefined): ShelfCondition[] {
		if (!rawRules?.trim()) return [];
		try {
			const parsed = JSON.parse(rawRules);
			if (Array.isArray(parsed?.conditions) && parsed.conditions.length > 0) {
				return parsed.conditions.map((condition: any) => normalizeCondition(condition));
			}
		} catch (e) {
			console.error('Failed to parse collection rules:', e);
		}
		return [];
	}

	function normalizeCondition(condition: Partial<ShelfCondition>): ShelfCondition {
		const field = fieldOptions.some(option => option.value === condition.field) ? String(condition.field) : 'status';
		const operatorOptions = getOperatorOptions(field);
		const operator = operatorOptions.some(option => option.value === condition.operator)
			? String(condition.operator)
			: operatorOptions[0]?.value || 'equals';
		let value = condition.value ?? defaultValueForField(field);
		if (field === 'status' && !statusOptions.some(option => option.value === value)) {
			value = 'unread';
		}
		if ((field === 'rating' || field === 'page_count') && typeof value === 'object') {
			value = '';
		}
		return { field, operator, value };
	}

	function parseAuthors(raw: string): string {
		if (!raw) return '';
		try {
			const parsed = JSON.parse(raw);
			return Array.isArray(parsed) ? parsed.join(', ') : raw;
		} catch {
			return raw;
		}
	}

	function isDefaultShelfIcon(value: string, withRules: boolean): boolean {
		const target = withRules ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
		const legacy = withRules ? 'sparkles' : 'bookmark';
		return !value || value === target || value === legacy || value === `prime|${legacy}`;
	}

	function resetForm() {
		errorMessage = '';
		showShelfIconPicker = false;
		exclusions = [];
		loadingExclusions = false;
		restoringBookId = null;
		clearingExclusions = false;
		isConvertingToManual = false;
		previewMatchCount = null;

		if (isEditing && shelf) {
			const parsedRules = parseShelfConditions(shelf.rules_json);
			shelfName = shelf.name || '';
			conditions = parsedRules;
			shelfIcon = shelf.icon || (parsedRules.length > 0 ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON);
			shelfSortBy = normalizeShelfSortBy(shelf.sort_by || (parsedRules.length > 0 ? 'added_at' : 'title'));
			shelfSortDir = shelf.sort_dir === 'desc' ? 'desc' : 'asc';
			if (shelf.id) {
				void loadExclusions(shelf.id);
			}
			return;
		}

		shelfName = '';
		conditions = initialMagic ? [getDefaultCondition()] : [];
		shelfIcon = conditions.length > 0 ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
		shelfSortBy = conditions.length > 0 ? 'added_at' : 'title';
		shelfSortDir = conditions.length > 0 ? 'desc' : 'asc';
	}

	async function loadExclusions(shelfId: number) {
		loadingExclusions = true;
		try {
			const response = await fetch(`/api/shelves/${shelfId}/exclusions`, { cache: 'no-store' });
			if (response.ok) {
				exclusions = await response.json();
			}
		} catch (e) {
			console.error('Failed to load excluded items:', e);
		} finally {
			loadingExclusions = false;
		}
	}

	async function restoreExclusion(bookId: number) {
		if (!shelf?.id || restoringBookId !== null) return;
		restoringBookId = bookId;
		try {
			const response = await fetch(`/api/shelves/${shelf.id}/exclusions/${bookId}`, { method: 'DELETE' });
			if (response.ok) {
				exclusions = exclusions.filter((item) => item.id !== bookId);
				void refreshRulePreview();
				await (window as any).refreshSidebar?.();
				if (typeof window !== 'undefined') {
					window.dispatchEvent(new CustomEvent('cryptorum:collection-updated', { detail: { id: shelf.id } }));
				}
			}
		} catch (e) {
			console.error('Failed to restore excluded item:', e);
		} finally {
			restoringBookId = null;
		}
	}

	async function clearAllExclusions() {
		if (!shelf?.id || clearingExclusions || exclusions.length === 0) return;
		clearingExclusions = true;
		try {
			const response = await fetch(`/api/shelves/${shelf.id}/exclusions`, { method: 'DELETE' });
			if (response.ok) {
				exclusions = [];
				void refreshRulePreview();
				await (window as any).refreshSidebar?.();
				if (typeof window !== 'undefined') {
					window.dispatchEvent(new CustomEvent('cryptorum:collection-updated', { detail: { id: shelf.id } }));
				}
			}
		} catch (e) {
			console.error('Failed to clear excluded items:', e);
		} finally {
			clearingExclusions = false;
		}
	}

	async function refreshRulePreview() {
		const token = ++previewRequestToken;
		if (conditions.length === 0) {
			previewMatchCount = null;
			previewLoading = false;
			return;
		}
		previewLoading = true;
		try {
			const response = await fetch('/api/shelves/preview-rules', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					rules_json: JSON.stringify({ conditions }),
					shelf_id: isEditing && shelf?.id ? shelf.id : 0
				})
			});
			if (token !== previewRequestToken) return;
			if (response.ok) {
				const data = await response.json();
				previewMatchCount = typeof data.matching_count === 'number' ? data.matching_count : 0;
			}
		} catch {
			if (token === previewRequestToken) previewMatchCount = null;
		} finally {
			if (token === previewRequestToken) previewLoading = false;
		}
	}

	function closeModal() {
		if (isSubmitting || isConvertingToManual) return;
		onClose?.();
	}

	function addCondition() {
		const wasEmpty = conditions.length === 0;
		conditions = [...conditions, getDefaultCondition()];
		if (wasEmpty && isDefaultShelfIcon(shelfIcon, false)) {
			shelfIcon = DEFAULT_MAGIC_SHELF_ICON;
		}
	}

	function removeCondition(index: number) {
		conditions = conditions.filter((_, i) => i !== index);
		if (conditions.length === 0 && isDefaultShelfIcon(shelfIcon, true)) {
			shelfIcon = DEFAULT_SHELF_ICON;
		}
	}

	function updateCondition(index: number, key: string, value: any) {
		conditions[index] = { ...conditions[index], [key]: value };
		conditions = [...conditions];
	}

	function updateConditionField(index: number, field: string) {
		const operator = getOperatorOptions(field)[0]?.value || 'equals';
		conditions[index] = { field, operator, value: defaultValueForField(field) };
		conditions = [...conditions];
	}

	function getOperatorOptions(field: string) {
		return operatorOptionsByField[field] || operatorOptionsByField.status;
	}

	function defaultValueForField(field: string) {
		if (field === 'status') return 'unread';
		return '';
	}

	function getValueInputType(field: string) {
		if (field === 'status') return 'select';
		if (field === 'rating' || field === 'page_count') return 'number';
		return 'text';
	}

	function getValueOptions(field: string) {
		if (field === 'status') return statusOptions;
		return [];
	}

	function selectShelfIcon(iconValue: string) {
		shelfIcon = iconValue;
	}

	function clearShelfIcon() {
		shelfIcon = hasRules ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
	}

	function normalizeShelfSortBy(value: string | undefined) {
		const normalized = value || 'title';
		return shelfSortOptions.some(option => option.value === normalized) ? normalized : 'title';
	}

	async function convertRulesToManual() {
		if (!isEditing || !shelf?.id || !hasRules || isConvertingToManual) return;
		if (!confirm('Keep all currently matching items as manual entries and remove the auto-include rules from this collection?')) {
			return;
		}
		isConvertingToManual = true;
		errorMessage = '';
		try {
			const response = await fetch(`/api/shelves/${shelf.id}/convert-to-manual`, {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ rules_json: JSON.stringify({ conditions }) })
			});
			if (!response.ok) {
				errorMessage = (await response.text()) || 'Failed to convert rules to manual';
				return;
			}
			const result = await response.json().catch(() => null);
			conditions = [];
			exclusions = [];
			previewMatchCount = null;
			if (isDefaultShelfIcon(shelfIcon, true)) {
				shelfIcon = DEFAULT_SHELF_ICON;
			}
			await (window as any).refreshSidebar?.();
			if (typeof window !== 'undefined') {
				window.dispatchEvent(new CustomEvent('cryptorum:collection-updated', { detail: { id: shelf.id } }));
			}
			onSaved?.({
				...shelf,
				is_magic: 0,
				rules_json: '',
				book_count: result?.book_count ?? shelf.book_count,
				excluded_count: 0
			});
		} catch (e) {
			console.error('Failed to convert rules to manual:', e);
			errorMessage = 'Failed to convert rules to manual';
		} finally {
			isConvertingToManual = false;
		}
	}

	async function saveShelf() {
		if (!shelfName.trim()) return;

		isSubmitting = true;
		errorMessage = '';
		const rulesJSON = conditions.length > 0 ? JSON.stringify({ conditions }) : '';
		const payload = {
			name: shelfName.trim(),
			icon: shelfIcon,
			is_magic: conditions.length > 0 ? 1 : 0,
			rules_json: rulesJSON,
			sort_by: shelfSortBy,
			sort_dir: shelfSortDir
		};

		try {
			const response = await fetch(isEditing ? `/api/shelves/${shelf?.id}` : '/api/shelves', {
				method: isEditing ? 'PUT' : 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			});

			if (!response.ok) {
				errorMessage = await response.text() || `Failed to ${isEditing ? 'update' : 'create'} collection`;
				return;
			}

			const saved = isEditing ? { ...shelf, ...payload } : await response.json();
			await (window as any).refreshSidebar?.();
			onSaved?.(saved);
			onClose?.();
		} catch (error) {
			console.error('Failed to save collection:', error);
			errorMessage = `Failed to ${isEditing ? 'update' : 'create'} collection`;
		} finally {
			isSubmitting = false;
		}
	}

	$effect(() => {
		if (!open) {
			lastResetKey = '';
			if (previewTimer) {
				clearTimeout(previewTimer);
				previewTimer = null;
			}
			return;
		}

		const resetKey = `${mode}:${shelf?.id ?? 'new'}:${initialMagic ? 'magic' : 'manual'}`;
		if (resetKey === lastResetKey) return;
		lastResetKey = resetKey;
		untrack(resetForm);
	});

	// Debounced live match preview whenever rules change while the modal is open
	$effect(() => {
		if (!open) return;
		const serialized = JSON.stringify(conditions);
		if (previewTimer) clearTimeout(previewTimer);
		if (conditions.length === 0) {
			previewMatchCount = null;
			previewLoading = false;
			return;
		}
		void serialized;
		previewTimer = setTimeout(() => {
			void refreshRulePreview();
		}, 180);
		return () => {
			if (previewTimer) {
				clearTimeout(previewTimer);
				previewTimer = null;
			}
		};
	});
</script>

{#if open}
	<div
		class="fixed inset-0 z-[11000] flex items-center justify-center bg-black/80 p-4"
		role="dialog"
		aria-modal="true"
		tabindex="-1"
		onkeydown={(event) => {
			if (event.key === 'Escape' && !showShelfIconPicker) closeModal();
		}}
	>
		<button
			type="button"
			class="absolute inset-0 z-0"
			aria-label="Close collection modal"
			onclick={closeModal}
		></button>

		<div class="relative z-10 flex max-h-[92vh] w-full max-w-3xl flex-col overflow-hidden rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] shadow-2xl">
			<div class="flex items-center justify-between gap-4 border-b border-[var(--color-surface-border)] px-5 py-3.5">
				<div>
					<h3 class="text-lg font-semibold text-[var(--color-surface-text)]">{isEditing ? 'Edit Collection' : 'Create Collection'}</h3>
					<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">
						{isEditing
							? 'Update collection details, default sort, auto-include rules, and excluded items.'
							: 'Organize items manually, automatically with rules, or combine both.'}
					</p>
				</div>
				<button
					type="button"
					class="inline-flex h-9 w-9 items-center justify-center rounded-md text-[var(--color-surface-text-muted)] hover:bg-[var(--color-surface-base)] hover:text-[var(--color-surface-text)]"
					aria-label="Close"
					onclick={closeModal}
				>
					<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
						<path d="M18 6 6 18"></path>
						<path d="m6 6 12 12"></path>
					</svg>
				</button>
			</div>

			<div class="min-h-0 flex-1 space-y-5 overflow-y-auto p-5">
				<div class="grid grid-cols-1 gap-4 md:grid-cols-2">
					<div>
						<label for="shelf-modal-name" class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">
							Collection Name
						</label>
						<input
							id="shelf-modal-name"
							type="text"
							bind:value={shelfName}
							placeholder="Enter collection name"
							class="h-11 w-full rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
						>
					</div>

					<div>
						<div class="mb-2 block text-sm font-medium text-[var(--color-surface-text)]">Icon</div>
						<div class="flex gap-2">
							<button
								type="button"
								onclick={() => showShelfIconPicker = true}
								aria-label="Choose collection icon"
								class="flex h-11 min-w-0 flex-1 items-center gap-3 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-2 text-left transition-colors hover:border-[var(--color-primary-500)]/60 hover:bg-[var(--color-surface-overlay)]"
							>
								<div class="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-[var(--color-surface-overlay)] text-[var(--color-primary-400)]">
									{#if currentShelfIcon?.svg}
										<div class="shelf-icon-preview h-5 w-5">{@html currentShelfIcon.svg}</div>
									{:else}
										<span class="text-xs font-semibold uppercase">{(shelfName || '?').slice(0, 1)}</span>
									{/if}
								</div>
								<div class="min-w-0 flex-1">
									<div class="truncate text-sm font-medium text-[var(--color-surface-text)]">
										{currentShelfIcon?.label || currentShelfIcon?.name || 'Default icon'}
									</div>
								</div>
							</button>
							{#if !isDefaultShelfIcon(shelfIcon, hasRules)}
								<button
									type="button"
									onclick={clearShelfIcon}
									class="inline-flex h-11 shrink-0 items-center rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 text-xs font-medium text-[var(--color-surface-text-muted)] transition-colors hover:border-[var(--color-primary-500)]/50 hover:text-[var(--color-surface-text)]"
								>
									Default
								</button>
							{/if}
						</div>
					</div>
				</div>

				<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
					<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">Default Sort</h4>
					<div class="mt-2 flex gap-2">
						<select
							bind:value={shelfSortBy}
							aria-label="Collection default sort"
							class="min-w-0 flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
						>
							{#each shelfSortOptions as option}
								<option value={option.value} class="bg-[var(--color-surface-overlay)] text-[var(--color-surface-text)]">{option.label}</option>
							{/each}
						</select>
						<button
							type="button"
							onclick={() => shelfSortDir = shelfSortDir === 'asc' ? 'desc' : 'asc'}
							class="shrink-0 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3.5 py-2 text-sm font-medium text-[var(--color-primary-400)] transition-colors hover:border-[var(--color-primary-500)]/50 hover:bg-[var(--color-surface-base)]"
							aria-label={shelfSortDir === 'asc' ? 'Sort ascending' : 'Sort descending'}
							title={shelfSortDir === 'asc' ? 'Sort ascending' : 'Sort descending'}
						>
							{shelfSortDir === 'asc' ? 'Ascending' : 'Descending'}
						</button>
					</div>
					<p class="mt-2 text-xs leading-5 text-[var(--color-surface-text-muted)]">Controls the initial order when this collection opens.</p>
				</div>

				<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
					<div class="flex flex-wrap items-center justify-between gap-3">
						<div class="flex min-w-0 flex-wrap items-center gap-2">
							<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">Auto-Include Rules</h4>
							{#if hasRules}
								<span class="inline-flex items-center gap-1 rounded-full border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 py-0.5 text-xs text-[var(--color-surface-text-muted)]">
									{#if previewLoading}
										Checking…
									{:else if previewMatchCount !== null}
										Matches {previewMatchCount.toLocaleString()} {previewMatchCount === 1 ? 'item' : 'items'}
									{/if}
								</span>
							{/if}
						</div>
						<div class="flex items-center gap-2">
							{#if isEditing && hasRules}
								<button
									type="button"
									onclick={convertRulesToManual}
									disabled={isConvertingToManual}
									class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-1.5 text-xs font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)]/50 hover:text-[var(--color-primary-400)] disabled:opacity-50"
								>
									{isConvertingToManual ? 'Converting…' : 'Convert to Manual'}
								</button>
							{/if}
							<button
								type="button"
								onclick={addCondition}
								class="accent-action shrink-0 rounded-lg px-3 py-1.5 text-sm font-medium transition-colors"
							>
								Add Rule
							</button>
						</div>
					</div>

					{#if conditions.length === 0}
						<p class="mt-2 text-xs leading-5 text-[var(--color-surface-text-muted)]">
							No rules configured. Add a rule to automatically include matching items alongside any books you add manually.
						</p>
					{:else}
						<div class="mt-3 space-y-2.5">
							{#each conditions as condition, index}
								<div class="flex flex-wrap items-center gap-2.5 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-3">
									<span class="w-6 text-xs font-semibold text-[var(--color-surface-text-muted)]">#{index + 1}</span>

									<select
										bind:value={condition.field}
										onchange={(e) => updateConditionField(index, (e.target as HTMLSelectElement).value)}
										class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
									>
										{#each fieldOptions as option}
											<option value={option.value}>{option.label}</option>
										{/each}
									</select>

									<select
										bind:value={condition.operator}
										onchange={(e) => updateCondition(index, 'operator', (e.target as HTMLSelectElement).value)}
										class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
									>
										{#each getOperatorOptions(condition.field) as option}
											<option value={option.value}>{option.label}</option>
										{/each}
									</select>

									{#if getValueInputType(condition.field) === 'select'}
										<select
											bind:value={condition.value}
											onchange={(e) => updateCondition(index, 'value', (e.target as HTMLSelectElement).value)}
											class="min-w-[140px] flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										>
											{#each getValueOptions(condition.field) as option}
												<option value={option.value}>{option.label}</option>
											{/each}
										</select>
									{:else if getValueInputType(condition.field) === 'number'}
										<input
											type="number"
											bind:value={condition.value}
											oninput={(e) => updateCondition(index, 'value', (e.target as HTMLInputElement).value)}
											class="min-w-[140px] flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
											placeholder="Enter value"
										>
									{:else}
										<input
											type="text"
											bind:value={condition.value}
											oninput={(e) => updateCondition(index, 'value', (e.target as HTMLInputElement).value)}
											class="min-w-[140px] flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] placeholder:text-[var(--color-surface-text-muted)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
											placeholder="Enter value"
										>
									{/if}

									<button
										type="button"
										onclick={() => removeCondition(index)}
										aria-label={`Remove rule ${index + 1}`}
										title="Remove rule"
										class="rounded p-1.5 text-red-400 transition-colors hover:bg-red-500/10 hover:text-red-300"
									>
										<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
										</svg>
									</button>
								</div>
							{/each}
						</div>

						<p class="mt-2.5 text-xs leading-5 text-[var(--color-surface-text-muted)]">
							All rules must match. Items you add manually stay included too, and removing a rule-matched item adds it to Excluded Items.
						</p>
					{/if}
				</div>

				{#if isEditing && (loadingExclusions || exclusions.length > 0)}
					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
						<div class="flex flex-wrap items-center justify-between gap-3">
							<div>
								<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">
									Excluded Items {#if exclusions.length > 0}<span class="font-normal text-[var(--color-surface-text-muted)]">({exclusions.length})</span>{/if}
								</h4>
								<p class="mt-1 text-xs leading-5 text-[var(--color-surface-text-muted)]">
									Items manually removed from this collection won't be re-added by auto-include rules until restored.
								</p>
							</div>
							{#if exclusions.length > 0}
								<button
									type="button"
									onclick={clearAllExclusions}
									disabled={clearingExclusions}
									class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-1.5 text-xs font-medium text-[var(--color-surface-text)] transition-colors hover:border-[var(--color-primary-500)]/50 hover:text-[var(--color-primary-400)] disabled:opacity-50"
								>
									{clearingExclusions ? 'Clearing…' : 'Clear All'}
								</button>
							{/if}
						</div>

						{#if loadingExclusions}
							<p class="mt-3 text-xs text-[var(--color-surface-text-muted)]">Loading excluded items…</p>
						{:else}
							<div class="mt-3 max-h-44 space-y-2 overflow-y-auto pr-1">
								{#each exclusions as item (item.id)}
									{@const authorText = parseAuthors(item.authors)}
									<div class="flex items-center justify-between gap-3 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-3 py-2">
										<div class="min-w-0 flex-1">
											<div class="truncate text-sm font-medium text-[var(--color-surface-text)]">{item.title || `Book #${item.id}`}</div>
											{#if authorText}
												<div class="truncate text-xs text-[var(--color-surface-text-muted)]">{authorText}</div>
											{/if}
										</div>
										<button
											type="button"
											onclick={() => restoreExclusion(item.id)}
											disabled={restoringBookId === item.id || clearingExclusions}
											class="shrink-0 rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-2.5 py-1 text-xs font-medium text-[var(--color-primary-400)] transition-colors hover:border-[var(--color-primary-500)]/60 hover:bg-[var(--color-surface-overlay)] disabled:opacity-50"
										>
											{restoringBookId === item.id ? 'Restoring…' : 'Restore'}
										</button>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				{/if}

				{#if errorMessage}
					<div class="rounded-lg border border-red-500/30 bg-red-500/10 px-5 py-3.5 text-sm text-red-300">{errorMessage}</div>
				{/if}
			</div>

			<div class="flex justify-end gap-3 border-t border-[var(--color-surface-border)] px-5 py-3.5">
				<button
					type="button"
					onclick={closeModal}
					class="rounded-lg px-4 py-2 text-[var(--color-surface-text-muted)] transition-colors hover:text-[var(--color-surface-text)]"
				>
					Cancel
				</button>
				<button
					type="button"
					onclick={saveShelf}
					disabled={!shelfName.trim() || isSubmitting || isConvertingToManual}
					class="accent-action rounded-lg px-4 py-2 font-medium transition-colors"
				>
					{isSubmitting ? 'Saving...' : isEditing ? 'Save Collection' : 'Create Collection'}
				</button>
			</div>
		</div>

		<LibraryIconPicker
			open={showShelfIconPicker}
			selectedIcon={shelfIcon}
			onSelect={selectShelfIcon}
			onClose={() => showShelfIconPicker = false}
		/>
	</div>
{/if}

<style>
	.shelf-icon-preview :global(svg) {
		display: block;
		height: 100%;
		width: 100%;
		overflow: visible;
	}
</style>
