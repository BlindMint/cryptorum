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

	interface Shelf {
		id?: number;
		name?: string;
		icon?: string;
		is_magic?: number;
		rules_json?: string;
		sort_by?: string;
		sort_dir?: string;
		book_count?: number;
	}

	interface Props {
		open: boolean;
		mode?: 'create' | 'edit';
		shelf?: Shelf | null;
		initialMagic?: boolean;
		allowMagicToggle?: boolean;
		onClose?: () => void;
		onSaved?: (shelf: Shelf) => void;
	}

	let {
		open = false,
		mode = 'create',
		shelf = null,
		initialMagic = false,
		allowMagicToggle = true,
		onClose,
		onSaved
	}: Props = $props();

	let shelfName = $state('');
	let shelfIcon = $state(DEFAULT_SHELF_ICON);
	let isMagicShelf = $state(false);
	let conditions = $state<ShelfCondition[]>([
		{ field: 'status', operator: 'equals', value: 'unread' }
	]);
	let isSubmitting = $state(false);
	let showShelfIconPicker = $state(false);
	let errorMessage = $state('');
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
	let shelfSortBy = $state('added_at');
	let shelfSortDir = $state<'asc' | 'desc'>('desc');

	function getDefaultConditions(): ShelfCondition[] {
		return [{ field: 'status', operator: 'equals', value: 'unread' }];
	}

	function parseShelfConditions(rawRules: string | undefined): ShelfCondition[] {
		if (!rawRules?.trim()) return getDefaultConditions();
		try {
			const parsed = JSON.parse(rawRules);
			if (Array.isArray(parsed?.conditions) && parsed.conditions.length > 0) {
				return parsed.conditions.map((condition: any) => normalizeCondition(condition));
			}
		} catch (e) {
			console.error('Failed to parse collection rules:', e);
		}
		return getDefaultConditions();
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

	function resetForm() {
		errorMessage = '';
		showShelfIconPicker = false;
		if (isEditing && shelf) {
			shelfName = shelf.name || '';
			shelfIcon = shelf.icon || (shelf.is_magic === 1 ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON);
			isMagicShelf = shelf.is_magic === 1;
			conditions = parseShelfConditions(shelf.rules_json);
			shelfSortBy = normalizeShelfSortBy(shelf.sort_by);
			shelfSortDir = shelf.sort_dir === 'asc' ? 'asc' : 'desc';
			return;
		}

		shelfName = '';
		isMagicShelf = allowMagicToggle ? initialMagic : false;
		shelfIcon = isMagicShelf ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
		conditions = getDefaultConditions();
		shelfSortBy = 'added_at';
		shelfSortDir = 'desc';
	}

	function closeModal() {
		if (isSubmitting) return;
		onClose?.();
	}

	function addCondition() {
		conditions = [...conditions, { field: 'status', operator: 'equals', value: 'unread' }];
	}

	function removeCondition(index: number) {
		if (conditions.length === 1) return;
		conditions.splice(index, 1);
		conditions = [...conditions];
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

	function getValueInputType(field: string, operator: string) {
		if (field === 'status') return 'select';
		if (field === 'rating') return 'number';
		if (field === 'page_count') return 'number';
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
		shelfIcon = isMagicShelf ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
	}

	function isDefaultShelfIcon(value: string, magic: boolean): boolean {
		const target = magic ? DEFAULT_MAGIC_SHELF_ICON : DEFAULT_SHELF_ICON;
		const legacy = magic ? 'sparkles' : 'bookmark';
		return !value || value === target || value === legacy || value === `prime|${legacy}`;
	}

	function setShelfKind(nextIsMagic: boolean) {
		isMagicShelf = nextIsMagic;
		if (nextIsMagic) {
			if (isDefaultShelfIcon(shelfIcon, false)) shelfIcon = DEFAULT_MAGIC_SHELF_ICON;
			return;
		}
		if (isDefaultShelfIcon(shelfIcon, true)) shelfIcon = DEFAULT_SHELF_ICON;
	}

	function normalizeShelfSortBy(value: string | undefined) {
		const normalized = value || 'added_at';
		return shelfSortOptions.some(option => option.value === normalized) ? normalized : 'added_at';
	}

	async function saveShelf() {
		if (!shelfName.trim()) return;

		isSubmitting = true;
		errorMessage = '';
		const payload = {
			name: shelfName.trim(),
			icon: shelfIcon,
			is_magic: isMagicShelf ? 1 : 0,
			rules_json: isMagicShelf ? JSON.stringify({ conditions }) : '',
			sort_by: isMagicShelf ? shelfSortBy : (shelf?.sort_by || 'title'),
			sort_dir: isMagicShelf ? shelfSortDir : (shelf?.sort_dir || 'asc')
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
			return;
		}

		const resetKey = `${mode}:${shelf?.id ?? 'new'}:${initialMagic ? 'magic' : 'manual'}:${allowMagicToggle ? 'toggle' : 'fixed'}`;
		if (resetKey === lastResetKey) return;
		lastResetKey = resetKey;
		untrack(resetForm);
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
					<h3 class="text-lg font-semibold text-[var(--color-surface-text)]">{isEditing ? 'Edit Collection' : isMagicShelf ? 'Create Smart Collection' : 'Create Collection'}</h3>
					<p class="mt-1 text-sm text-[var(--color-surface-text-muted)]">
						{isEditing
							? isMagicShelf
								? 'Update smart collection rules, sort order, and display settings.'
								: 'Update collection name and display settings.'
							: isMagicShelf
								? 'Automatically organize items based on rules.'
								: 'Manually organize items into a collection.'}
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
							{#if !isDefaultShelfIcon(shelfIcon, isMagicShelf)}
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
					<div class="flex flex-wrap items-center justify-between gap-3">
						<div>
							<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">Collection Type</h4>
							<p class="mt-1 text-xs leading-5 text-[var(--color-surface-text-muted)]">
								{isMagicShelf
									? 'Smart collections automatically include items that match all rules below.'
									: 'Manual collections are curated from the collection page using Add Books.'}
							</p>
						</div>
						{#if !isEditing && allowMagicToggle}
							<div class="inline-flex rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] p-1">
								<button
									type="button"
									onclick={() => setShelfKind(false)}
									class="inline-flex items-center rounded-md border px-3 py-1.5 text-sm font-medium transition-colors {isMagicShelf ? 'border-transparent text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]' : 'border-[var(--color-primary-500)]/45 bg-[var(--color-primary-500)]/10 text-[var(--color-primary-400)]'}"
								>
									Manual
								</button>
								<button
									type="button"
									onclick={() => setShelfKind(true)}
									class="inline-flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-sm font-medium transition-colors {isMagicShelf ? 'border-[var(--color-primary-500)]/45 bg-[var(--color-primary-500)]/10 text-[var(--color-primary-400)]' : 'border-transparent text-[var(--color-surface-text-muted)] hover:text-[var(--color-surface-text)]'}"
								>
									<svg class="h-3.5 w-3.5 {isMagicShelf ? 'text-purple-300' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 3v4M3 5h4M6 17v4m-2-2h4m5-16l2.286 6.857L21 12l-5.714 2.143L13 21l-2.286-6.857L5 12l5.714-2.143L13 3z"></path>
									</svg>
									Smart
								</button>
							</div>
						{:else}
							<span class="inline-flex items-center gap-1.5 rounded-md border border-[var(--color-surface-border)] bg-[var(--color-surface-overlay)] px-2.5 py-1 text-xs font-medium uppercase tracking-wide {isMagicShelf ? 'text-purple-300' : 'text-[var(--color-primary-400)]'}">
								{#if isMagicShelf}
									<svg class="h-3.5 w-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 3v4M3 5h4M6 17v4m-2-2h4m5-16l2.286 6.857L21 12l-5.714 2.143L13 21l-2.286-6.857L5 12l5.714-2.143L13 3z"></path>
									</svg>
									<span>Smart</span>
								{:else}
									<span>Manual</span>
								{/if}
							</span>
						{/if}
					</div>
				</div>

				{#if isMagicShelf}
					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
						<div class="mb-3 flex items-center justify-between gap-3">
							<div>
								<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">Rules</h4>
								<p class="mt-1 text-xs text-[var(--color-surface-text-muted)]">All conditions must be met for an item to appear in this collection.</p>
							</div>
							<button
								type="button"
								onclick={addCondition}
								class="accent-action shrink-0 rounded-lg px-3 py-1.5 text-sm font-medium transition-colors"
							>
								Add Rule
							</button>
						</div>

						<div class="space-y-2.5">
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

									{#if getValueInputType(condition.field, condition.operator) === 'select'}
										<select
											bind:value={condition.value}
											onchange={(e) => updateCondition(index, 'value', (e.target as HTMLSelectElement).value)}
											class="min-w-[140px] flex-1 rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] px-3 py-1.5 text-sm text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
										>
											{#each getValueOptions(condition.field) as option}
												<option value={option.value}>{option.label}</option>
											{/each}
										</select>
									{:else if getValueInputType(condition.field, condition.operator) === 'number'}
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
										class="rounded p-1.5 text-red-400 transition-colors hover:bg-red-500/10 hover:text-red-300 disabled:cursor-not-allowed disabled:opacity-40"
										disabled={conditions.length === 1}
									>
										<svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
										</svg>
									</button>
								</div>
							{/each}
						</div>
					</div>

					<div class="rounded-lg border border-[var(--color-surface-border)] bg-[var(--color-surface-base)] p-4">
						<h4 class="text-sm font-semibold text-[var(--color-surface-text)]">Default Sort</h4>
						<div class="mt-2 flex gap-2">
							<select
								bind:value={shelfSortBy}
								aria-label="Smart collection default sort"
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
						<p class="mt-2 text-xs leading-5 text-[var(--color-surface-text-muted)]">Controls the initial order when this smart collection opens.</p>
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
					disabled={!shelfName.trim() || isSubmitting}
					class="accent-action rounded-lg px-4 py-2 font-medium transition-colors"
				>
					{isSubmitting ? 'Saving...' : isEditing ? 'Save Collection' : isMagicShelf ? 'Create Smart Collection' : 'Create Collection'}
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
