<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { lenientSearchMatch } from '$lib/utils/search';
	import {
		loadMetadataSuggestions,
		metadataSuggestions,
		type MetadataSuggestionField
	} from '$lib/stores/metadataSuggestions';

	interface Props {
		value: string;
		placeholder?: string;
		field: MetadataSuggestionField;
		multiple?: boolean;
		onchange: (value: string) => void;
		id?: string;
	}

	let { value = $bindable(''), placeholder = '', field, multiple, onchange, id }: Props = $props();

	let suggestions: string[] = $state([]);
	let showDropdown = $state(false);
	let filteredSuggestions: string[] = $state([]);
	let selectedIndex = $state(-1);
	let inputElement: HTMLInputElement | null = $state(null);
	let debounceTimer: ReturnType<typeof setTimeout> | null = null;
	let blurTimer: ReturnType<typeof setTimeout> | null = null;

	function isMultipleValueField(): boolean {
		return multiple ?? (field === 'genres' || field === 'tags');
	}

	function getLastSegment(input: string): { before: string; segment: string; after: string } {
		if (!isMultipleValueField()) {
			return { before: '', segment: input, after: '' };
		}
		const lastCommaIndex = input.lastIndexOf(',');
		if (lastCommaIndex === -1) {
			return { before: '', segment: input, after: '' };
		}
		return {
			before: input.slice(0, lastCommaIndex + 1),
			segment: input.slice(lastCommaIndex + 1),
			after: ''
		};
	}

	function filterSuggestions(segment: string): string[] {
		if (!segment.trim()) {
			return suggestions.slice(0, 20);
		}
		const lower = segment.toLowerCase();
		return suggestions
			.filter(s => s.toLowerCase().includes(lower) || lenientSearchMatch(segment, s))
			.sort((a, b) => {
				const aLower = a.toLowerCase();
				const bLower = b.toLowerCase();
				const aStarts = aLower.startsWith(lower);
				const bStarts = bLower.startsWith(lower);
				if (aStarts !== bStarts) return aStarts ? -1 : 1;
				return a.localeCompare(b);
			})
			.slice(0, 20);
	}

	function clearDebounceTimer() {
		if (!debounceTimer) return;
		clearTimeout(debounceTimer);
		debounceTimer = null;
	}

	function clearBlurTimer() {
		if (!blurTimer) return;
		clearTimeout(blurTimer);
		blurTimer = null;
	}

	function updateFilteredSuggestions() {
		const { segment } = getLastSegment(value);
		filteredSuggestions = filterSuggestions(segment);
		showDropdown = filteredSuggestions.length > 0;
		selectedIndex = -1;
	}

	function handleInput(e: Event) {
		const target = e.target as HTMLInputElement;
		value = target.value;
		onchange(value);

		clearDebounceTimer();
		debounceTimer = setTimeout(() => {
			updateFilteredSuggestions();
			debounceTimer = null;
		}, 150);
	}

	function handleFocus() {
		clearBlurTimer();
		updateFilteredSuggestions();
	}

	function handleBlur() {
		clearBlurTimer();
		blurTimer = setTimeout(() => {
			showDropdown = false;
			selectedIndex = -1;
			blurTimer = null;
		}, 120);
	}

	function handleKeydown(e: KeyboardEvent) {
		if (!showDropdown) return;

		switch (e.key) {
			case 'ArrowDown':
				e.preventDefault();
				selectedIndex = Math.min(selectedIndex + 1, filteredSuggestions.length - 1);
				break;
			case 'ArrowUp':
				e.preventDefault();
				selectedIndex = Math.max(selectedIndex - 1, -1);
				break;
			case 'Enter':
				e.preventDefault();
				if (selectedIndex >= 0 && selectedIndex < filteredSuggestions.length) {
					selectSuggestion(filteredSuggestions[selectedIndex]);
				}
				break;
			case 'Escape':
				e.preventDefault();
				e.stopPropagation();
				showDropdown = false;
				selectedIndex = -1;
				break;
		}
	}

	function selectSuggestion(suggestion: string) {
		clearBlurTimer();
		clearDebounceTimer();
		const { before } = getLastSegment(value);
		const separator = before && isMultipleValueField() ? ' ' : '';
		value = before + separator + suggestion;
		onchange(value);
		showDropdown = false;
		selectedIndex = -1;
	}

	function handleSuggestionPointerDown(event: PointerEvent, suggestion: string) {
		event.preventDefault();
		selectSuggestion(suggestion);
	}

	$effect(() => {
		const unsubscribe = metadataSuggestions.subscribe((state) => {
			suggestions = state[field] ?? [];
		});
		void loadMetadataSuggestions();
		return unsubscribe;
	});

	$effect(() => {
		suggestions;
		untrack(() => {
			if (inputElement && document.activeElement === inputElement) {
				updateFilteredSuggestions();
			}
		});
	});

	onDestroy(() => {
		clearDebounceTimer();
		clearBlurTimer();
	});
</script>

<div class="relative">
	<input
		bind:this={inputElement}
		{id}
		type="text"
		{value}
		{placeholder}
		oninput={handleInput}
		onfocus={handleFocus}
		onblur={handleBlur}
		onkeydown={handleKeydown}
		class="w-full bg-[var(--color-surface-700)] border border-[var(--color-surface-border)] rounded px-3 py-2 text-[var(--color-surface-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary-500)]"
	/>

	{#if showDropdown && filteredSuggestions.length > 0}
		<div class="floating-surface absolute left-0 right-0 top-full z-50 mt-1 max-h-60 overflow-y-auto overflow-x-hidden rounded-lg border">
			<ul class="px-1 py-1">
				{#each filteredSuggestions as suggestion, i}
					<li>
						<button
							type="button"
							onpointerdown={(event) => handleSuggestionPointerDown(event, suggestion)}
							onmouseenter={() => selectedIndex = i}
							class="autocomplete-option w-full rounded-md px-3 py-2 text-left text-[var(--color-surface-text)] transition-all duration-150 ease-out focus-visible:outline-none {i === selectedIndex ? 'active' : ''}"
						>
							<span class="block truncate">{suggestion}</span>
						</button>
					</li>
				{/each}
			</ul>
		</div>
	{/if}
</div>

<style>
	.autocomplete-option:hover,
	.autocomplete-option.active {
		background: color-mix(in srgb, var(--color-surface-text, #e2e8f0) 8%, transparent);
		transform: translateX(2px);
	}
</style>
